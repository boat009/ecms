package schedule

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/attach"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/valid"
)

const (
	statusPending = "PENDING_L1_APPROVAL"
	maxPhotos     = 100
	listDays      = 30
)

type ReportSummary struct {
	ID           uuid.UUID `json:"id"`
	DocNo        string    `json:"docNo"`
	ProjectID    uuid.UUID `json:"projectId"`
	ProjectCode  string    `json:"projectCode"`
	ProjectName  string    `json:"projectName"`
	ReportDate   string    `json:"reportDate"`
	TaskCount    int       `json:"taskCount"`
	PhotoCount   int       `json:"photoCount"`
	DelayedSync  bool      `json:"delayedSync"`
	ClockSuspect bool      `json:"clockSuspect"`
	Status       string    `json:"status"`
	CreatedBy    string    `json:"createdBy"`
	CreatedAt    time.Time `json:"createdAt"`
}

// Entry คือความคืบหน้าหนึ่งงาน PreviousPct คือค่าที่อนุมัติแล้วก่อนรายงานนี้
type Entry struct {
	TaskID      uuid.UUID       `json:"taskId"`
	WBSCode     string          `json:"wbsCode"`
	Name        string          `json:"name"`
	PreviousPct decimal.Decimal `json:"previousPct"`
	NewPct      decimal.Decimal `json:"newPct"`
	Reason      *string         `json:"reason"`
}

type ReportPhoto struct {
	ID               uuid.UUID  `json:"id"`
	TaskID           *uuid.UUID `json:"taskId"`
	Latitude         *float64   `json:"latitude"`
	Longitude        *float64   `json:"longitude"`
	DeviceCapturedAt time.Time  `json:"deviceCapturedAt"`
	ServerSyncedAt   time.Time  `json:"serverSyncedAt"`
	DelayedSync      bool       `json:"delayedSync"`
	ClockSuspect     bool       `json:"clockSuspect"`
}

type Report struct {
	ReportSummary
	Weather          *string             `json:"weather"`
	Manpower         *int                `json:"manpower"`
	Obstacles        *string             `json:"obstacles"`
	Note             *string             `json:"note"`
	DeviceCapturedAt *time.Time          `json:"deviceCapturedAt"`
	ServerSyncedAt   time.Time           `json:"serverSyncedAt"`
	Version          int                 `json:"version"`
	CanEdit          bool                `json:"canEdit"`
	Entries          []Entry             `json:"entries"`
	Photos           []ReportPhoto       `json:"photos"`
	Route            *approval.RouteView `json:"route"`
}

// ฉบับร่างเห็นเฉพาะผู้เขียน $1 คือผู้ดู
const reportSQL = `
	SELECT r.id, r.doc_no, p.id, p.code, p.name, r.report_date::text, (SELECT count(*)::int FROM project.progress_entries WHERE report_id = r.id),
	  (SELECT count(*)::int FROM project.daily_report_photos WHERE report_id = r.id), r.delayed_sync, r.clock_suspect, r.status, u.display_name, r.created_at
	FROM project.daily_reports r JOIN project.projects p ON p.id = r.project_id JOIN iam.users u ON u.id = r.created_by
	WHERE (r.status <> 'DRAFT' OR r.created_by = $1)`

// ListReports คืนรายงานตามวันที่และโครงการ ค่าเริ่มต้นคือ 30 วันล่าสุด รายงานที่ยังไม่จบแสดงเสมอไม่ว่าเก่าเท่าใด
func (s *Service) ListReports(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	from, to := q.Get("from"), q.Get("to")
	if from == "" {
		from = time.Now().In(db.Bangkok).AddDate(0, 0, -listDays).Format(time.DateOnly)
	}
	if to == "" {
		to = db.Today()
	}
	f := valid.Fields{}
	f.Check(valid.Date(from), "from", "วันที่ไม่ถูกต้อง")
	f.Check(valid.Date(to), "to", "วันที่ไม่ถูกต้อง")
	var project *uuid.UUID
	if v := q.Get("projectId"); v != "" {
		id, err := uuid.Parse(v)
		f.Check(err == nil, "projectId", "โครงการไม่ถูกต้อง")
		project = &id
	}
	if err := f.Err(); err != nil {
		return err
	}
	u := auth.Current(r.Context())
	var out []ReportSummary
	err := s.db.InTx(r.Context(), u.Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[ReportSummary](r.Context(), tx, reportSQL+`
			AND (r.report_date BETWEEN $2 AND $3 OR r.status IN ('DRAFT','PENDING_L1_APPROVAL','RETURNED')) AND ($4::uuid IS NULL OR r.project_id = $4)
			ORDER BY r.report_date DESC, r.doc_no DESC`, u.ID, from, to, project)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

func (s *Service) GetReport(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondReport(w, r, http.StatusOK, id)
}

func (s *Service) respondReport(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	d := &Report{}
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		found, err := db.List[ReportSummary](ctx, tx, reportSQL+` AND r.id = $2`, u.ID, id)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return httpx.ErrNotFound
		}
		d.ReportSummary = found[0]
		var creator uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT weather, manpower, obstacles, note, device_captured_at, server_synced_at, version, created_by FROM project.daily_reports WHERE id = $1`, id).
			Scan(&d.Weather, &d.Manpower, &d.Obstacles, &d.Note, &d.DeviceCapturedAt, &d.ServerSyncedAt, &d.Version, &creator); err != nil {
			return err
		}
		d.CanEdit = creator == u.ID && reportEditable(d.Status)
		// ชื่องานใช้แผนที่ใช้งานอยู่ ถ้างานถูกเอาออกแล้วใช้แผนล่าสุดที่เคยมี
		if d.Entries, err = db.List[Entry](ctx, tx, `
			SELECT e.task_id, n.code, n.name, coalesce(e.previous_pct, t.physical_pct), e.new_pct, e.reason
			FROM project.progress_entries e JOIN project.schedule_tasks t ON t.id = e.task_id
			CROSS JOIN LATERAL (SELECT w.code, bt.name, bt.seq FROM project.baseline_tasks bt JOIN project.schedule_baselines b ON b.id = bt.baseline_id JOIN project.wbs_codes w ON w.id = bt.wbs_id
			  WHERE bt.task_id = e.task_id AND b.status IN ('ACTIVE','SUPERSEDED') ORDER BY b.revision DESC LIMIT 1) n
			WHERE e.report_id = $1 ORDER BY n.seq, n.name`, id); err != nil {
			return err
		}
		// พิกัดเป็นข้อมูลส่วนบุคคล แสดงเฉพาะผู้ถ่ายและสายอนุมัติแผนงาน (NFR-2.3)
		if d.Photos, err = db.List[ReportPhoto](ctx, tx, `
			SELECT a.id, p.task_id, CASE WHEN $2 THEN a.latitude::float8 END, CASE WHEN $2 THEN a.longitude::float8 END, a.device_captured_at, a.server_synced_at, a.delayed_sync, a.clock_suspect
			FROM project.daily_report_photos p JOIN core.attachments a ON a.id = p.attachment_id WHERE p.report_id = $1 ORDER BY a.device_captured_at, a.id`,
			id, creator == u.ID || u.Can("timeline", "APPROVE")); err != nil {
			return err
		}
		d.Route, err = approval.LatestRoute(ctx, tx, docReport, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, status, d)
}

func reportEditable(status string) bool { return status == "DRAFT" || status == "RETURNED" }

type EntryInput struct {
	TaskID uuid.UUID       `json:"taskId"`
	NewPct decimal.Decimal `json:"newPct"`
	Reason string          `json:"reason"`
}

type ReportContent struct {
	ReportDate string       `json:"reportDate"`
	Weather    string       `json:"weather"`
	Manpower   *int         `json:"manpower"`
	Obstacles  string       `json:"obstacles"`
	Note       string       `json:"note"`
	Entries    []EntryInput `json:"entries"`
}

func (in *ReportContent) validate(ctx context.Context, tx pgx.Tx, project uuid.UUID, f valid.Fields) error {
	text := func(s *string, field string) {
		*s = strings.TrimSpace(*s)
		f.Check(len(*s) <= 6000, field, "ข้อความยาวเกิน 2,000 ตัวอักษร")
	}
	text(&in.Weather, "weather")
	text(&in.Obstacles, "obstacles")
	text(&in.Note, "note")
	f.Check(valid.Date(in.ReportDate), "reportDate", "โปรดระบุวันที่รายงาน")
	f.Check(in.ReportDate <= db.Today(), "reportDate", "วันที่รายงานต้องไม่อยู่ในอนาคต")
	f.Check(in.Manpower == nil || *in.Manpower >= 0 && *in.Manpower <= 100000, "manpower", "จำนวนแรงงานไม่ถูกต้อง")

	rows, err := tx.Query(ctx, `SELECT bt.task_id FROM project.baseline_tasks bt JOIN project.schedule_baselines b ON b.id = bt.baseline_id WHERE b.project_id = $1 AND b.status = 'ACTIVE'`, project)
	if err != nil {
		return err
	}
	planned := map[uuid.UUID]bool{}
	var id uuid.UUID
	if _, err := pgx.ForEachRow(rows, []any{&id}, func() error { planned[id] = true; return nil }); err != nil {
		return err
	}
	for i := range in.Entries {
		e, key := &in.Entries[i], fmt.Sprintf("entries.%d.", i)
		text(&e.Reason, key+"reason")
		f.Check(planned[e.TaskID], key+"taskId", "งานนี้ไม่อยู่ในแผนปัจจุบัน หรือซ้ำกับบรรทัดอื่น")
		delete(planned, e.TaskID)
		f.Check(valid.Decimal(e.NewPct, 2) && e.NewPct.LessThanOrEqual(hundred), key+"newPct", "ต้องอยู่ระหว่าง 0 ถึง 100 และมีทศนิยมไม่เกิน 2 ตำแหน่ง")
	}
	return f.Err()
}

func saveEntries(ctx context.Context, tx pgx.Tx, id uuid.UUID, entries []EntryInput) error {
	b := &pgx.Batch{}
	b.Queue(`DELETE FROM project.progress_entries WHERE report_id = $1`, id)
	for _, e := range entries {
		b.Queue(`INSERT INTO project.progress_entries (report_id, task_id, new_pct, reason) VALUES ($1, $2, $3, nullif($4, ''))`, id, e.TaskID, e.NewPct, e.Reason)
	}
	return tx.SendBatch(ctx, b).Close()
}

// requireReporter: เฉพาะวิศวกรสนามและโฟร์แมนของโครงการบันทึกความคืบหน้าได้ (FR-2.2)
func requireReporter(ctx context.Context, tx pgx.Tx, project, user uuid.UUID) error {
	var ok bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM project.project_members m JOIN project.projects p ON p.id = m.project_id
		WHERE p.id = $1 AND p.status <> 'CLOSED' AND m.user_id = $2 AND m.role_code IN ('SITE_ENGINEER','FOREMAN') AND m.removed_at IS NULL)`, project, user).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return httpx.ErrForbidden
	}
	return nil
}

// CreateReport รับรายงานที่แอปสร้าง id เองขณะออฟไลน์ ส่งซ้ำด้วย Idempotency-Key เดิมได้ฉบับเดิม
// ถ้าแก้ข้อมูลหลังส่งไปแล้ว ระบบตอบ ALREADY_SYNCED ให้แอปโหลดฉบับบนเซิร์ฟเวอร์แล้วใช้ PUT
func (s *Service) CreateReport(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		ID        uuid.UUID `json:"id"`
		ProjectID uuid.UUID `json:"projectId"`
		ReportContent
		attach.Capture
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var id uuid.UUID
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (uuid.UUID, error) {
			if err := requireReporter(ctx, tx, in.ProjectID, u.ID); err != nil {
				return in.ID, err
			}
			f := valid.Fields{}
			f.Check(in.ID != uuid.Nil, "id", "ต้องส่ง id ที่แอปสร้าง")
			in.Capture.Check(f, time.Now())
			if err := in.validate(ctx, tx, in.ProjectID, f); err != nil {
				return in.ID, err
			}
			docNo, err := db.NextDocNo(ctx, tx, "DR")
			if err != nil {
				return in.ID, err
			}
			_, err = tx.Exec(ctx, `
				INSERT INTO project.daily_reports (id, doc_no, project_id, report_date, weather, manpower, obstacles, note, device_captured_at, monotonic_elapsed_ms, last_server_offset_ms,
				  delayed_sync, clock_suspect, created_by, last_server_sync_at)
				VALUES ($1, $2, $3, $4, nullif($5, ''), $6, nullif($7, ''), nullif($8, ''), $9, $10, $11, $12, $13, $14, $15)`,
				in.ID, docNo, in.ProjectID, in.ReportDate, in.Weather, in.Manpower, in.Obstacles, in.Note, in.DeviceCapturedAt, in.MonotonicElapsedMS, in.LastServerOffsetMS,
				in.DelayedSync, in.Suspect, u.ID, in.LastServerSyncAt)
			if db.Violates(err, "daily_reports_pkey") {
				return in.ID, httpx.NewError(http.StatusConflict, "ALREADY_SYNCED", "รายงานนี้ส่งขึ้นระบบแล้ว โปรดโหลดฉบับล่าสุดก่อนแก้ไข")
			}
			if err != nil {
				return in.ID, err
			}
			if err := saveEntries(ctx, tx, in.ID, in.Entries); err != nil {
				return in.ID, err
			}
			return in.ID, audit.Write(ctx, tx, u.ID, "CREATE", docReport, in.ID.String(),
				map[string]any{"doc_no": docNo, "report_date": in.ReportDate, "tasks": len(in.Entries), "delayed_sync": in.DelayedSync, "clock_suspect": in.Suspect})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondReport(w, r, http.StatusCreated, id)
}

type lockedReport struct {
	DocNo, Date string
	ProjectID   uuid.UUID
	Version     int
}

// lockReport ล็อกฉบับที่ผู้เขียนยังแก้ได้
func lockReport(ctx context.Context, tx pgx.Tx, id, user uuid.UUID) (lockedReport, error) {
	var d lockedReport
	var status string
	var creator uuid.UUID
	err := tx.QueryRow(ctx, `SELECT doc_no, report_date::text, project_id, status, created_by, version FROM project.daily_reports WHERE id = $1 FOR UPDATE`, id).
		Scan(&d.DocNo, &d.Date, &d.ProjectID, &status, &creator, &d.Version)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return d, httpx.ErrNotFound
	case err != nil:
		return d, err
	case creator != user:
		return d, httpx.ErrForbidden
	case !reportEditable(status):
		return d, httpx.ErrConflict
	}
	return d, requireReporter(ctx, tx, d.ProjectID, user)
}

func (s *Service) UpdateReport(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		ReportContent
		Version int `json:"version"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		d, err := lockReport(ctx, tx, id, u.ID)
		if err != nil {
			return err
		}
		if d.Version != in.Version {
			return httpx.ErrConflict
		}
		if err := in.validate(ctx, tx, d.ProjectID, valid.Fields{}); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE project.daily_reports SET report_date = $2, weather = nullif($3, ''), manpower = $4, obstacles = nullif($5, ''), note = nullif($6, ''), version = version + 1 WHERE id = $1`,
			id, in.ReportDate, in.Weather, in.Manpower, in.Obstacles, in.Note); err != nil {
			return err
		}
		if err := saveEntries(ctx, tx, id, in.Entries); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docReport, id.String(), map[string]any{"doc_no": d.DocNo, "report_date": in.ReportDate, "tasks": len(in.Entries)})
	})
	if err != nil {
		return err
	}
	return s.respondReport(w, r, http.StatusOK, id)
}

// SubmitReport ส่งให้ PM อนุมัติ แผนหลักยังไม่เปลี่ยนจนกว่าจะอนุมัติ (FR-2.2)
func (s *Service) SubmitReport(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		d, err := lockReport(ctx, tx, id, u.ID)
		if err != nil {
			return err
		}
		if d.Version != version {
			return httpx.ErrConflict
		}
		type line struct {
			Name     string
			Current  decimal.Decimal
			New      decimal.Decimal
			Explains bool
			Photo    bool
			Planned  bool
		}
		lines, err := db.List[line](ctx, tx, `
			SELECT coalesce((SELECT bt.name FROM project.baseline_tasks bt WHERE bt.task_id = t.id LIMIT 1), ''), t.physical_pct, e.new_pct, e.reason IS NOT NULL,
			  EXISTS (SELECT 1 FROM project.daily_report_photos p WHERE p.report_id = e.report_id AND p.task_id = e.task_id),
			  EXISTS (SELECT 1 FROM project.baseline_tasks bt JOIN project.schedule_baselines b ON b.id = bt.baseline_id AND b.status = 'ACTIVE' WHERE bt.task_id = t.id)
			FROM project.progress_entries e JOIN project.schedule_tasks t ON t.id = e.task_id WHERE e.report_id = $1 ORDER BY t.id FOR SHARE OF t`, id)
		if err != nil {
			return err
		}
		var hasNote bool
		if err := tx.QueryRow(ctx, `SELECT coalesce(note, obstacles) IS NOT NULL FROM project.daily_reports WHERE id = $1`, id).Scan(&hasNote); err != nil {
			return err
		}
		f := valid.Fields{}
		f.Check(len(lines) > 0 || hasNote, "entries", "ต้องมีความคืบหน้าอย่างน้อย 1 งาน หรือบันทึกประจำวัน")
		for i, l := range lines {
			key := fmt.Sprintf("progress.%d.", i)
			f.Check(l.Planned, key+"task", l.Name+": งานนี้ไม่อยู่ในแผนปัจจุบันแล้ว")
			f.Check(l.New.GreaterThanOrEqual(l.Current) || l.Explains, key+"reason",
				fmt.Sprintf("%s: ความคืบหน้าลดจาก %s%% ที่อนุมัติแล้วเหลือ %s%% ต้องระบุเหตุผล", l.Name, l.Current, l.New))
			f.Check(l.Photo || l.New.Equal(l.Current), key+"photo", l.Name+": ต้องมีรูปถ่ายอย่างน้อย 1 รูป")
		}
		if err := f.Err(); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE project.progress_entries e SET previous_pct = t.physical_pct FROM project.schedule_tasks t WHERE t.id = e.task_id AND e.report_id = $1`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE project.daily_reports SET status = $2, version = version + 1 WHERE id = $1`, id, statusPending); err != nil {
			return err
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docReport, DocID: id, DocNo: d.DocNo, Title: "รายงานประจำวันที่ " + d.Date, Variant: "ANY", ProjectID: &d.ProjectID, CreatedBy: u.ID})
	})
	if err != nil {
		return err
	}
	return s.respondReport(w, r, http.StatusOK, id)
}

// onReportDecided นำความคืบหน้าเข้าแผนหลักเมื่อ PM อนุมัติ
// ค่าปัจจุบันของงานมาจากรายงานที่อนุมัติแล้วซึ่งวันที่ล่าสุด รายงานย้อนหลังที่อนุมัติทีหลังจึงไม่ทับค่าที่ใหม่กว่า
func (s *Service) onReportDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, _ uuid.UUID) error {
	if outcome != approval.Approved {
		_, err := tx.Exec(ctx, `UPDATE project.daily_reports SET status = $2, version = version + 1 WHERE id = $1`, id, outcome)
		return err
	}
	var project uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT project_id FROM project.daily_reports WHERE id = $1`, id).Scan(&project); err != nil {
		return err
	}
	if err := lockProject(ctx, tx, project); err != nil {
		return err
	}
	type problem struct {
		Name    string
		Dropped bool
	}
	problems, err := db.List[problem](ctx, tx, `
		SELECT coalesce((SELECT bt.name FROM project.baseline_tasks bt WHERE bt.task_id = t.id LIMIT 1), ''), a.task_id IS NULL
		FROM project.progress_entries e JOIN project.daily_reports r ON r.id = e.report_id JOIN project.schedule_tasks t ON t.id = e.task_id
		LEFT JOIN (SELECT bt.task_id FROM project.baseline_tasks bt JOIN project.schedule_baselines b ON b.id = bt.baseline_id AND b.status = 'ACTIVE') a ON a.task_id = t.id
		WHERE e.report_id = $1 AND (a.task_id IS NULL OR e.new_pct < t.physical_pct AND e.reason IS NULL AND NOT EXISTS (
		  SELECT 1 FROM project.progress_entries o JOIN project.daily_reports n ON n.id = o.report_id WHERE o.task_id = t.id AND n.status = 'APPROVED' AND n.report_date > r.report_date))
		ORDER BY t.id`, id)
	if err != nil {
		return err
	}
	if len(problems) > 0 {
		if p := problems[0]; p.Dropped {
			return httpx.NewError(http.StatusConflict, "TASK_REMOVED", p.Name+" ถูกเอาออกจากแผนแล้ว โปรดส่งกลับให้ผู้รายงานแก้ไข")
		}
		return httpx.NewError(http.StatusConflict, "PROGRESS_DECREASED", problems[0].Name+" มีความคืบหน้าที่อนุมัติแล้วสูงกว่าในรายงานนี้ โปรดส่งกลับให้ผู้รายงานระบุเหตุผล")
	}
	if _, err := tx.Exec(ctx, `UPDATE project.daily_reports SET status = 'APPROVED', approved_at = clock_timestamp(), version = version + 1 WHERE id = $1`, id); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		WITH e AS (
		  SELECT x.task_id, x.new_pct, r.report_date, r.approved_at FROM project.progress_entries x JOIN project.daily_reports r ON r.id = x.report_id AND r.status = 'APPROVED'
		  WHERE x.task_id IN (SELECT task_id FROM project.progress_entries WHERE report_id = $1)),
		last AS (SELECT DISTINCT ON (task_id) task_id, new_pct FROM e ORDER BY task_id, report_date DESC, approved_at DESC)
		UPDATE project.schedule_tasks t SET physical_pct = l.new_pct,
		  actual_start = CASE WHEN l.new_pct > 0 THEN (SELECT min(report_date) FROM e WHERE e.task_id = l.task_id AND e.new_pct > 0) END,
		  actual_finish = CASE WHEN l.new_pct = 100 THEN (SELECT min(a.report_date) FROM e a WHERE a.task_id = l.task_id AND a.new_pct = 100
		    AND NOT EXISTS (SELECT 1 FROM e b WHERE b.task_id = a.task_id AND b.new_pct < 100 AND b.report_date > a.report_date)) END
		FROM last l WHERE t.id = l.task_id`, id)
	return err
}

// ---- รูปถ่าย

// PutPhoto รับรูปทีละรูปตาม id ที่แอปสร้าง ส่งรูปเดิมซ้ำได้โดยไม่เกิดรายการใหม่
func (s *Service) PutPhoto(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	photoID, err := httpx.PathID(r, "photoId")
	if err != nil {
		return err
	}
	photo, err := attach.ReadPhoto(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		d, err := lockReport(ctx, tx, id, u.ID)
		if err != nil {
			return err
		}
		var count int
		var reported bool
		if err := tx.QueryRow(ctx, `
			SELECT (SELECT count(*) FROM project.daily_report_photos WHERE report_id = $1 AND attachment_id <> $3),
			  $2::uuid IS NULL OR EXISTS (SELECT 1 FROM project.progress_entries WHERE report_id = $1 AND task_id = $2)`, id, photo.TaskID, photoID).Scan(&count, &reported); err != nil {
			return err
		}
		if !reported {
			return httpx.Invalid(map[string]string{"taskId": "งานนี้ไม่อยู่ในรายงาน"})
		}
		if count >= maxPhotos {
			return httpx.NewError(http.StatusUnprocessableEntity, "TOO_MANY_PHOTOS", "รายงานหนึ่งฉบับมีรูปได้ไม่เกิน 100 รูป")
		}
		added, err := attach.Save(ctx, tx, s.photos, photoID, attach.Owner{Type: docReport, ID: id, ProjectID: &d.ProjectID}, photo, u.ID)
		if err != nil || !added {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO project.daily_report_photos (attachment_id, report_id, task_id) VALUES ($1, $2, $3)`, photoID, id, photo.TaskID); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "ADD_PHOTO", docReport, id.String(), map[string]any{"photo": photoID, "delayed_sync": photo.DelayedSync, "clock_suspect": photo.Suspect})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Service) DeletePhoto(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	photoID, err := httpx.PathID(r, "photoId")
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var key string
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		if _, err := lockReport(ctx, tx, id, u.ID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM project.daily_report_photos WHERE attachment_id = $1 AND report_id = $2`, photoID, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.ErrNotFound
		}
		if err := tx.QueryRow(ctx, `DELETE FROM core.attachments WHERE id = $1 RETURNING object_key`, photoID).Scan(&key); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "REMOVE_PHOTO", docReport, id.String(), map[string]any{"photo": photoID})
	})
	if err != nil {
		return err
	}
	if err := s.photos.Delete(ctx, key); err != nil { // แถวถูกลบแล้ว ไฟล์ที่ค้างจึงไม่มีใครเปิดได้
		slog.WarnContext(ctx, "delete photo", "key", key, "error", err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Service) GetPhoto(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	photoID, err := httpx.PathID(r, "photoId")
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	return s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		var visible bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM project.daily_reports WHERE id = $1 AND (status <> 'DRAFT' OR created_by = $2))`, id, u.ID).Scan(&visible); err != nil {
			return err
		}
		if !visible {
			return httpx.ErrNotFound
		}
		return attach.Serve(ctx, w, tx, s.photos, photoID, docReport, id)
	})
}
