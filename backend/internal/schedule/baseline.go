package schedule

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/valid"
)

const (
	maxTasks    = 2000
	maxPlanBody = 2 << 20
)

type BaselineSummary struct {
	ID              uuid.UUID `json:"id"`
	DocNo           string    `json:"docNo"`
	ProjectID       uuid.UUID `json:"projectId"`
	ProjectCode     string    `json:"projectCode"`
	ProjectName     string    `json:"projectName"`
	Revision        int       `json:"revision"`
	Reason          string    `json:"reason"`
	TaskCount       int       `json:"taskCount"`
	PlannedStart    *string   `json:"plannedStart"`
	PlannedFinish   *string   `json:"plannedFinish"`
	DeliveryDate    *string   `json:"deliveryDate"`
	AffectsDelivery bool      `json:"affectsDelivery"`
	Status          string    `json:"status"`
	CreatedBy       string    `json:"createdBy"`
	CreatedAt       time.Time `json:"createdAt"`
}

// BaselineTask คืองานในแผนฉบับหนึ่งเทียบกับฉบับก่อนหน้า
type BaselineTask struct {
	Work
	Predecessors   string  `json:"predecessors"`
	PreviousStart  *string `json:"previousStart"`
	PreviousFinish *string `json:"previousFinish"`
}

type RemovedTask struct {
	WBSCode string `json:"wbsCode"`
	Name    string `json:"name"`
}

type Baseline struct {
	BaselineSummary
	Version          int                 `json:"version"`
	CanEdit          bool                `json:"canEdit"`
	PreviousRevision *int                `json:"previousRevision"`
	PreviousFinish   *string             `json:"previousPlannedFinish"`
	Tasks            []BaselineTask      `json:"tasks"`
	Removed          []RemovedTask       `json:"removedTasks"`
	Route            *approval.RouteView `json:"route"`
}

// ฉบับที่ยังไม่ส่งแสดงผลกระทบตามวันส่งมอบปัจจุบัน ฉบับที่ส่งแล้วแสดงค่าที่ใช้เลือกเส้นทางอนุมัติ
const baselineSQL = `
	SELECT b.id, 'PLAN-' || p.code || '-R' || b.revision, p.id, p.code, p.name, b.revision, b.reason, x.n::int, x.start::text, x.finish::text, d.day::text,
	  coalesce(x.finish > d.day, false), b.status, u.display_name, b.created_at
	FROM project.schedule_baselines b JOIN project.projects p ON p.id = b.project_id JOIN iam.users u ON u.id = b.created_by
	CROSS JOIN LATERAL (SELECT count(*) AS n, min(planned_start) AS start, max(planned_finish) AS finish FROM project.baseline_tasks WHERE baseline_id = b.id) x
	CROSS JOIN LATERAL (SELECT CASE WHEN b.status IN ('DRAFT','RETURNED') THEN ` + deliverySQL + ` ELSE b.delivery_date END AS day) d`

func (s *Service) ListBaselines(w http.ResponseWriter, r *http.Request) error {
	var out []BaselineSummary
	err := s.db.InTx(r.Context(), auth.Current(r.Context()).Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[BaselineSummary](r.Context(), tx, baselineSQL+` ORDER BY p.code, b.revision DESC`)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

func (s *Service) GetBaseline(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondBaseline(w, r, http.StatusOK, id)
}

func (s *Service) respondBaseline(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	b := &Baseline{}
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		found, err := db.List[BaselineSummary](ctx, tx, baselineSQL+` WHERE b.id = $1`, id)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return httpx.ErrNotFound
		}
		b.BaselineSummary = found[0]

		// ฉบับก่อนหน้าคือฉบับที่เคยใช้งานล่าสุดก่อนฉบับนี้
		var previous *uuid.UUID
		if err := tx.QueryRow(ctx, `
			SELECT b.version, p.pm_id IS NOT DISTINCT FROM $2 AND p.status <> 'CLOSED', q.id, q.revision, (SELECT max(planned_finish)::text FROM project.baseline_tasks WHERE baseline_id = q.id)
			FROM project.schedule_baselines b JOIN project.projects p ON p.id = b.project_id
			LEFT JOIN LATERAL (SELECT id, revision FROM project.schedule_baselines WHERE project_id = b.project_id AND revision < b.revision AND status IN ('ACTIVE','SUPERSEDED')
			  ORDER BY revision DESC LIMIT 1) q ON true
			WHERE b.id = $1`, id, u.ID).Scan(&b.Version, &b.CanEdit, &previous, &b.PreviousRevision, &b.PreviousFinish); err != nil {
			return err
		}
		b.CanEdit = b.CanEdit && baselineEditable(b.Status)
		if b.Tasks, err = db.List[BaselineTask](ctx, tx, `
			SELECT `+workColumns+`, '', o.planned_start::text, o.planned_finish::text
			FROM `+workTables+` LEFT JOIN project.baseline_tasks o ON o.baseline_id = $2 AND o.task_id = bt.task_id WHERE bt.baseline_id = $1 ORDER BY bt.seq`, id, previous); err != nil {
			return err
		}
		links, err := loadLinks(ctx, tx, id)
		if err != nil {
			return err
		}
		for i := range b.Tasks {
			b.Tasks[i].Predecessors = links[b.Tasks[i].ID]
		}
		if b.Removed, err = db.List[RemovedTask](ctx, tx, `
			SELECT w.code, o.name FROM project.baseline_tasks o JOIN project.wbs_codes w ON w.id = o.wbs_id
			WHERE o.baseline_id = $2 AND NOT EXISTS (SELECT 1 FROM project.baseline_tasks bt WHERE bt.baseline_id = $1 AND bt.task_id = o.task_id) ORDER BY o.seq`, id, previous); err != nil {
			return err
		}
		b.Route, err = approval.LatestRoute(ctx, tx, docBaseline, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, status, b)
}

// loadLinks คืนข้อความงานก่อนหน้าของแต่ละงาน โดยอ้างลำดับงานในฉบับเดียวกัน
func loadLinks(ctx context.Context, tx pgx.Tx, baseline uuid.UUID) (map[uuid.UUID]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT d.successor_id, bt.seq, d.kind, d.lag_days FROM project.baseline_dependencies d
		JOIN project.baseline_tasks bt ON bt.baseline_id = d.baseline_id AND bt.task_id = d.predecessor_id WHERE d.baseline_id = $1 ORDER BY bt.seq`, baseline)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]string{}
	var successor uuid.UUID
	var seq int
	var l link
	_, err = pgx.ForEachRow(rows, []any{&successor, &seq, &l.kind, &l.lag}, func() error {
		l.pred = seq - 1
		if out[successor] != "" {
			out[successor] += ", "
		}
		out[successor] += l.String()
		return nil
	})
	return out, err
}

func baselineEditable(status string) bool { return status == "DRAFT" || status == "RETURNED" }

// TaskInput คือหนึ่งบรรทัดของแผน ID ว่างเมื่อเป็นงานใหม่ งานเดิมต้องส่ง ID เพื่อให้ความคืบหน้าติดไปกับแผนใหม่
type TaskInput struct {
	ID            *uuid.UUID      `json:"id"`
	WBSCode       string          `json:"wbsCode"`
	Name          string          `json:"name"`
	WeightPct     decimal.Decimal `json:"weightPct"`
	PlannedStart  string          `json:"plannedStart"`
	PlannedFinish string          `json:"plannedFinish"`
	Predecessors  string          `json:"predecessors"`
}

type BaselineInput struct {
	ProjectID uuid.UUID   `json:"projectId"`
	Reason    string      `json:"reason"`
	Tasks     []TaskInput `json:"tasks"`
	Version   int         `json:"version"`
}

// plan คือผลตรวจแผนที่พร้อมบันทึก
type plan struct {
	links    [][]link
	critical []bool
}

func loadWBS(ctx context.Context, tx pgx.Tx) (map[string]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `SELECT id, code FROM project.wbs_codes WHERE is_active`)
	if err != nil {
		return nil, err
	}
	out := map[string]uuid.UUID{}
	var id uuid.UUID
	var code string
	_, err = pgx.ForEachRow(rows, []any{&id, &code}, func() error { out[code] = id; return nil })
	return out, err
}

// checkTasks ตรวจทุกงาน ความสัมพันธ์ และคำนวณ Critical Path ใช้ทั้งตอนอ่านไฟล์และตอนบันทึก
func checkTasks(tasks []TaskInput, wbs map[string]uuid.UUID, add func(row int, field, message string)) plan {
	out := plan{links: make([][]link, len(tasks))}
	spans := make([]span, len(tasks))
	sound := true
	for i := range tasks {
		t := &tasks[i]
		fail := func(field, message string) { add(i, field, message) }
		t.WBSCode, t.Name = strings.ToUpper(strings.TrimSpace(t.WBSCode)), strings.TrimSpace(t.Name)
		if _, ok := wbs[t.WBSCode]; !ok {
			fail("wbsCode", "ไม่พบรหัส WBS "+t.WBSCode+" ในระบบ")
		}
		if t.Name == "" || len(t.Name) > 1500 {
			fail("name", "โปรดระบุชื่องาน ไม่เกิน 500 ตัวอักษร")
		}
		if !valid.Decimal(t.WeightPct, 4) || t.WeightPct.GreaterThan(hundred) {
			fail("weightPct", "น้ำหนักต้องอยู่ระหว่าง 0 ถึง 100 และมีทศนิยมไม่เกิน 4 ตำแหน่ง")
		}
		if !valid.Date(t.PlannedStart) || !valid.Date(t.PlannedFinish) {
			fail("plannedStart", "โปรดระบุวันเริ่มและวันเสร็จ")
			sound = false
			continue
		}
		spans[i] = span{dayNumber(t.PlannedStart), dayNumber(t.PlannedFinish) + 1}
		if t.PlannedFinish < t.PlannedStart {
			fail("plannedFinish", "วันเสร็จต้องไม่ก่อนวันเริ่ม")
			sound = false
		}
	}
	for i := range tasks {
		links, problem := parseLinks(tasks[i].Predecessors, i, len(tasks))
		if problem != "" {
			add(i, "predecessors", problem)
			sound = false
			continue
		}
		out.links[i] = links
	}
	if !sound {
		return out
	}
	critical, ok := criticalPath(spans, out.links)
	if !ok {
		add(0, "predecessors", "ความสัมพันธ์ของงานวนกลับมาที่งานเดิม โปรดตรวจช่องงานก่อนหน้า")
		return out
	}
	for i, links := range out.links {
		for _, l := range links {
			if spans[i].start < l.earliest(spans[l.pred], spans[i].end-spans[i].start) {
				add(i, "plannedStart", fmt.Sprintf("วันที่ขัดกับงานก่อนหน้า %s (%s)", l, tasks[l.pred].Name))
				break
			}
		}
	}
	out.critical = critical
	return out
}

func (in *BaselineInput) validate(ctx context.Context, tx pgx.Tx) (plan, map[string]uuid.UUID, error) {
	f := valid.Fields{}
	f.Check(in.ProjectID != uuid.Nil, "projectId", "โปรดเลือกโครงการ")
	f.Text(&in.Reason, "reason", "โปรดระบุเหตุผลของแผนฉบับนี้")
	f.Check(len(in.Tasks) > 0, "tasks", "ต้องมีอย่างน้อย 1 งาน")
	if len(in.Tasks) > maxTasks {
		return plan{}, nil, httpx.Invalid(map[string]string{"tasks": "มีได้ไม่เกิน 2,000 งาน"})
	}
	wbs, err := loadWBS(ctx, tx)
	if err != nil {
		return plan{}, nil, err
	}
	checked := checkTasks(in.Tasks, wbs, func(row int, field, message string) { f.Check(false, fmt.Sprintf("tasks.%d.%s", row, field), message) })

	rows, err := tx.Query(ctx, `SELECT id FROM project.schedule_tasks WHERE project_id = $1`, in.ProjectID)
	if err != nil {
		return plan{}, nil, err
	}
	known := map[uuid.UUID]bool{}
	var id uuid.UUID
	if _, err := pgx.ForEachRow(rows, []any{&id}, func() error { known[id] = true; return nil }); err != nil {
		return plan{}, nil, err
	}
	for i, t := range in.Tasks {
		if t.ID != nil {
			f.Check(known[*t.ID], fmt.Sprintf("tasks.%d.name", i), "งานนี้ไม่ใช่ของโครงการนี้ หรือซ้ำกับบรรทัดอื่น")
			delete(known, *t.ID)
		}
	}
	return checked, wbs, f.Err()
}

func (s *Service) CreateBaseline(w http.ResponseWriter, r *http.Request) error {
	var in BaselineInput
	if err := httpx.DecodeUpTo(w, r, maxPlanBody, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var id uuid.UUID
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (id uuid.UUID, err error) {
			if in.ProjectID != uuid.Nil {
				if err := requirePM(ctx, tx, in.ProjectID, u.ID); err != nil {
					return id, err
				}
			}
			p, wbs, err := in.validate(ctx, tx)
			if err != nil {
				return id, err
			}
			err = tx.QueryRow(ctx, `
				INSERT INTO project.schedule_baselines (project_id, revision, reason, status, created_by)
				SELECT $1, coalesce(max(revision), 0) + 1, $2, 'DRAFT', $3 FROM project.schedule_baselines WHERE project_id = $1 RETURNING id`, in.ProjectID, in.Reason, u.ID).Scan(&id)
			if db.Violates(err, "schedule_baselines_one_open") || db.Violates(err, "schedule_baselines_project_id_revision_key") {
				return id, httpx.Invalid(map[string]string{"projectId": "โครงการนี้มีแผนที่กำลังจัดทำหรือรออนุมัติอยู่แล้ว"})
			}
			if err != nil {
				return id, err
			}
			if err := saveTasks(ctx, tx, id, in, p, wbs); err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docBaseline, id.String(), map[string]any{"tasks": len(in.Tasks), "reason": in.Reason})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondBaseline(w, r, http.StatusCreated, id)
}

func saveTasks(ctx context.Context, tx pgx.Tx, id uuid.UUID, in BaselineInput, p plan, wbs map[string]uuid.UUID) error {
	b := &pgx.Batch{}
	b.Queue(`DELETE FROM project.baseline_dependencies WHERE baseline_id = $1`, id)
	b.Queue(`DELETE FROM project.baseline_tasks WHERE baseline_id = $1`, id)
	ids := make([]uuid.UUID, len(in.Tasks))
	for i, t := range in.Tasks {
		if t.ID != nil {
			ids[i] = *t.ID
		} else {
			ids[i] = uuid.New()
			b.Queue(`INSERT INTO project.schedule_tasks (id, project_id) VALUES ($1, $2)`, ids[i], in.ProjectID)
		}
		b.Queue(`INSERT INTO project.baseline_tasks (baseline_id, task_id, seq, wbs_id, name, weight_pct, planned_start, planned_finish, is_critical) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			id, ids[i], i+1, wbs[t.WBSCode], t.Name, t.WeightPct, t.PlannedStart, t.PlannedFinish, p.critical[i])
	}
	for i, links := range p.links {
		for _, l := range links {
			b.Queue(`INSERT INTO project.baseline_dependencies (baseline_id, predecessor_id, successor_id, kind, lag_days) VALUES ($1, $2, $3, $4, $5)`, id, ids[l.pred], ids[i], l.kind, l.lag)
		}
	}
	// งานใหม่ที่ถูกลบออกจากร่างก่อนเคยใช้ที่อื่น
	b.Queue(`DELETE FROM project.schedule_tasks t WHERE project_id = $1 AND NOT EXISTS (SELECT 1 FROM project.baseline_tasks bt WHERE bt.task_id = t.id)`, in.ProjectID)
	return tx.SendBatch(ctx, b).Close()
}

var errBaselineLocked = httpx.NewError(http.StatusConflict, "BASELINE_LOCKED", "แก้วันที่ใน Baseline ตรงไม่ได้ โปรดสร้างคำขอปรับแผน")

type lockedBaseline struct {
	DocNo     string
	ProjectID uuid.UUID
}

func lockBaseline(ctx context.Context, tx pgx.Tx, id, user uuid.UUID, version int) (lockedBaseline, error) {
	var b lockedBaseline
	var status string
	var current int
	err := tx.QueryRow(ctx, `
		SELECT 'PLAN-' || p.code || '-R' || b.revision, b.project_id, b.status, b.version
		FROM project.schedule_baselines b JOIN project.projects p ON p.id = b.project_id WHERE b.id = $1 FOR UPDATE OF b`, id).Scan(&b.DocNo, &b.ProjectID, &status, &current)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, httpx.ErrNotFound
	}
	if err != nil {
		return b, err
	}
	if err := requirePM(ctx, tx, b.ProjectID, user); err != nil {
		return b, err
	}
	if status == "ACTIVE" || status == "SUPERSEDED" {
		return b, errBaselineLocked
	}
	if current != version || !baselineEditable(status) {
		return b, httpx.ErrConflict
	}
	return b, nil
}

func (s *Service) UpdateBaseline(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in BaselineInput
	if err := httpx.DecodeUpTo(w, r, maxPlanBody, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		b, err := lockBaseline(ctx, tx, id, u.ID, in.Version)
		if err != nil {
			return err
		}
		if in.ProjectID != b.ProjectID {
			return httpx.Invalid(map[string]string{"projectId": "ย้ายแผนไปโครงการอื่นไม่ได้"})
		}
		p, wbs, err := in.validate(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE project.schedule_baselines SET reason = $2, version = version + 1 WHERE id = $1`, id, in.Reason); err != nil {
			return err
		}
		if err := saveTasks(ctx, tx, id, in, p, wbs); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docBaseline, id.String(), map[string]any{"tasks": len(in.Tasks), "reason": in.Reason})
	})
	if err != nil {
		return err
	}
	return s.respondBaseline(w, r, http.StatusOK, id)
}

// startedTasksMissing คืนชื่องานที่มีความคืบหน้าอนุมัติแล้วแต่ไม่อยู่ในแผนฉบับนี้ ถ้าปล่อยไปความคืบหน้าของโครงการจะหาย
func startedTasksMissing(ctx context.Context, tx pgx.Tx, baseline, project uuid.UUID) ([]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT bt.name FROM project.schedule_tasks t JOIN project.baseline_tasks bt ON bt.task_id = t.id
		JOIN project.schedule_baselines b ON b.id = bt.baseline_id AND b.status = 'ACTIVE'
		WHERE t.project_id = $2 AND t.physical_pct > 0 AND NOT EXISTS (SELECT 1 FROM project.baseline_tasks n WHERE n.baseline_id = $1 AND n.task_id = t.id) ORDER BY bt.seq LIMIT 5`, baseline, project)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// SubmitBaseline เลือก TOA #15B เมื่อวันจบแผนเลยวันส่งมอบตามสัญญา มิฉะนั้น #15A (FR-2.3)
func (s *Service) SubmitBaseline(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		b, err := lockBaseline(ctx, tx, id, u.ID, version)
		if err != nil {
			return err
		}
		var weight decimal.Decimal
		var closedWBS []string
		if err := tx.QueryRow(ctx, `
			SELECT sum(bt.weight_pct), coalesce(array_agg(DISTINCT w.code) FILTER (WHERE NOT w.is_active), '{}')
			FROM project.baseline_tasks bt JOIN project.wbs_codes w ON w.id = bt.wbs_id WHERE bt.baseline_id = $1`, id).Scan(&weight, &closedWBS); err != nil {
			return err
		}
		missing, err := startedTasksMissing(ctx, tx, id, b.ProjectID)
		if err != nil {
			return err
		}
		f := valid.Fields{}
		f.Check(weight.Equal(hundred), "tasks", "น้ำหนักงานรวมต้องเท่ากับ 100% ตอนนี้ "+weight.String()+"%")
		f.Check(len(closedWBS) == 0, "wbs", "รหัส WBS ถูกปิดใช้แล้ว: "+strings.Join(closedWBS, ", "))
		f.Check(len(missing) == 0, "removedTasks", "งานที่มีความคืบหน้าแล้วต้องอยู่ในแผน: "+strings.Join(missing, ", "))
		if err := f.Err(); err != nil {
			return err
		}
		var affects bool
		if err := tx.QueryRow(ctx, `
			UPDATE project.schedule_baselines b SET status = 'PENDING_APPROVAL', version = b.version + 1, delivery_date = `+deliverySQL+`,
			  affects_delivery = coalesce((SELECT max(planned_finish) FROM project.baseline_tasks WHERE baseline_id = b.id) > `+deliverySQL+`, false)
			FROM project.projects p WHERE b.id = $1 AND p.id = b.project_id RETURNING b.affects_delivery`, id).Scan(&affects); err != nil {
			return err
		}
		in := approval.Submission{DocType: docBaseline, DocID: id, DocNo: b.DocNo, Title: "แผนหลักของโครงการ", Variant: "NO_DELIVERY_IMPACT", ProjectID: &b.ProjectID, CreatedBy: u.ID}
		if affects {
			in.Variant, in.Tags = "DELIVERY_IMPACT", []string{"DELIVERY_IMPACT"}
		}
		return s.approvals.Submit(ctx, tx, in)
	})
	if err != nil {
		return err
	}
	return s.respondBaseline(w, r, http.StatusOK, id)
}

// onBaselineDecided เปลี่ยนแผนที่ใช้งานเมื่ออนุมัติครบ ฉบับเดิมเก็บไว้เป็น SUPERSEDED
func (s *Service) onBaselineDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, _ uuid.UUID) error {
	if outcome != approval.Approved {
		_, err := tx.Exec(ctx, `UPDATE project.schedule_baselines SET status = $2, version = version + 1 WHERE id = $1`, id, outcome)
		return err
	}
	var project uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT project_id FROM project.schedule_baselines WHERE id = $1`, id).Scan(&project); err != nil {
		return err
	}
	if err := lockProject(ctx, tx, project); err != nil {
		return err
	}
	// สัญญาหรือความคืบหน้าอาจเปลี่ยนระหว่างรออนุมัติ
	var understated bool
	if err := tx.QueryRow(ctx, `
		SELECT NOT b.affects_delivery AND coalesce((SELECT max(planned_finish) FROM project.baseline_tasks WHERE baseline_id = b.id) > `+deliverySQL+`, false)
		FROM project.schedule_baselines b JOIN project.projects p ON p.id = b.project_id WHERE b.id = $1`, id).Scan(&understated); err != nil {
		return err
	}
	if understated {
		return httpx.NewError(http.StatusConflict, "DELIVERY_CHANGED", "วันส่งมอบเปลี่ยนหลังส่งอนุมัติ แผนนี้จึงกระทบวันส่งมอบแล้ว โปรดส่งกลับให้ PM ส่งใหม่")
	}
	missing, err := startedTasksMissing(ctx, tx, id, project)
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		return httpx.NewError(http.StatusConflict, "TASKS_STARTED", "มีงานที่เริ่มแล้วแต่ไม่อยู่ในแผนนี้ โปรดส่งกลับให้ PM แก้ไข: "+strings.Join(missing, ", "))
	}
	if _, err := tx.Exec(ctx, `UPDATE project.schedule_baselines SET status = 'SUPERSEDED', version = version + 1 WHERE project_id = $1 AND status = 'ACTIVE'`, project); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE project.schedule_baselines SET status = 'ACTIVE', approved_at = now(), version = version + 1 WHERE id = $1`, id)
	return err
}

// currentTasks คืนงานของแผนที่ใช้งานอยู่ ใช้จับคู่งานในไฟล์นำเข้าและเติมไฟล์แม่แบบ
func currentTasks(ctx context.Context, tx pgx.Tx, project uuid.UUID) ([]TaskInput, error) {
	var baseline uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM project.schedule_baselines WHERE project_id = $1 AND status = 'ACTIVE'`, project).Scan(&baseline)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	works, err := db.List[Work](ctx, tx, `SELECT `+workColumns+` FROM `+workTables+` WHERE bt.baseline_id = $1 ORDER BY bt.seq`, baseline)
	if err != nil {
		return nil, err
	}
	links, err := loadLinks(ctx, tx, baseline)
	if err != nil {
		return nil, err
	}
	out := make([]TaskInput, len(works))
	for i, t := range works {
		out[i] = TaskInput{&t.ID, t.WBSCode, t.Name, t.WeightPct, t.PlannedStart, t.PlannedFinish, links[t.ID]}
	}
	return out, nil
}

func sortedCodes(wbs map[string]uuid.UUID) []string { return slices.Sorted(maps.Keys(wbs)) }
