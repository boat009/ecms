package site

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/cost"
	"ecms/backend/internal/finance"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/crypt"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/valid"
)

var dayHours = decimal.NewFromInt(24)

type TimesheetLineInput struct {
	WorkerID uuid.UUID       `json:"workerId"`
	WBSID    uuid.UUID       `json:"wbsId"`
	Hours    decimal.Decimal `json:"hours"`
}

type TimesheetInput struct {
	ProjectID uuid.UUID            `json:"projectId"`
	WorkDate  string               `json:"workDate"`
	Note      string               `json:"note"`
	Lines     []TimesheetLineInput `json:"lines"`
	Version   int                  `json:"version"`
}

func (in *TimesheetInput) validate() error {
	f := valid.Fields{}
	f.Check(in.ProjectID != uuid.Nil, "projectId", "โปรดเลือกโครงการ")
	f.Check(valid.Date(in.WorkDate) && in.WorkDate <= db.Today(), "workDate", "ต้องเป็นวันที่ไม่เกินวันนี้")
	in.Note = strings.TrimSpace(in.Note)
	f.Check(len([]rune(in.Note)) <= 500, "note", "ข้อความยาวเกิน 500 ตัวอักษร")
	f.Check(len(in.Lines) > 0 && len(in.Lines) <= 500, "lines", "ต้องมี 1 ถึง 500 รายการ")
	seen, total := map[[2]uuid.UUID]bool{}, map[uuid.UUID]decimal.Decimal{}
	for i, l := range in.Lines {
		key := fmt.Sprintf("lines.%d.", i)
		f.Check(l.WorkerID != uuid.Nil, key+"workerId", "โปรดเลือกคนงานหรือเครื่องจักร")
		f.Check(l.WBSID != uuid.Nil, key+"wbsId", "โปรดเลือก WBS")
		f.Check(!seen[[2]uuid.UUID{l.WorkerID, l.WBSID}], key+"workerId", "มีคนนี้ใน WBS เดียวกันแล้ว")
		seen[[2]uuid.UUID{l.WorkerID, l.WBSID}] = true
		f.Check(l.Hours.Sign() > 0 && valid.Decimal(l.Hours, 2) && l.Hours.LessThanOrEqual(dayHours), key+"hours", "ต้องมากกว่า 0 และไม่เกิน 24 ชั่วโมง")
		if f.Err() == nil {
			total[l.WorkerID] = total[l.WorkerID].Add(l.Hours)
			f.Check(total[l.WorkerID].LessThanOrEqual(dayHours), key+"hours", "รวมทุก WBS แล้วเกิน 24 ชั่วโมงต่อวัน")
		}
	}
	return f.Err()
}

// ---- อ่านข้อมูล

type Worker struct {
	ID         uuid.UUID `json:"id"`
	EmployeeID string    `json:"employeeId"`
	Name       string    `json:"name"`
	Kind       string    `json:"kind"`
}

// ListWorkers คืนรายชื่อจาก HR Feed ไม่มีอัตราค่าจ้างใน API ใด (FR-6.2)
func (s *Service) ListWorkers(w http.ResponseWriter, r *http.Request) error {
	var out []Worker
	err := s.db.InTx(r.Context(), auth.Current(r.Context()).Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[Worker](r.Context(), tx, `SELECT id, employee_id, display_name, kind FROM site.workers WHERE status = 'ACTIVE' ORDER BY kind, employee_id`)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

type TimesheetSummary struct {
	ID          uuid.UUID        `json:"id"`
	DocNo       string           `json:"docNo"`
	ProjectID   uuid.UUID        `json:"projectId"`
	ProjectCode string           `json:"projectCode"`
	ProjectName string           `json:"projectName"`
	WorkDate    string           `json:"workDate"`
	Workers     int              `json:"workers"`
	Hours       decimal.Decimal  `json:"hours"`
	Cost        *decimal.Decimal `json:"cost"`
	Status      string           `json:"status"`
	CreatedBy   string           `json:"createdBy"`
	CreatedAt   time.Time        `json:"createdAt"`
	CreatorID   uuid.UUID        `json:"-"`
}

const timesheetSQL = `
	SELECT t.id, t.doc_no, p.id, p.code, p.name, t.work_date::text, l.workers, l.hours, l.cost, t.status, u.display_name, t.created_at, t.created_by
	FROM site.timesheets t JOIN project.projects p ON p.id = t.project_id JOIN iam.users u ON u.id = t.created_by
	CROSS JOIN LATERAL (SELECT count(DISTINCT worker_id)::int AS workers, coalesce(sum(hours), 0) AS hours, sum(cost_amount) AS cost FROM site.timesheet_lines WHERE timesheet_id = t.id) l`

func (s *Service) ListTimesheets(w http.ResponseWriter, r *http.Request) error {
	u := auth.Current(r.Context())
	var out []TimesheetSummary
	err := s.db.InTx(r.Context(), u.Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[TimesheetSummary](r.Context(), tx, timesheetSQL+` ORDER BY t.work_date DESC, t.doc_no DESC LIMIT 300`)
		return err
	})
	if err != nil {
		return err
	}
	if u.HidesCost {
		for i := range out {
			out[i].Cost = nil
		}
	}
	return httpx.JSON(w, http.StatusOK, out)
}

type TimesheetLine struct {
	WorkerID   uuid.UUID       `json:"workerId"`
	EmployeeID string          `json:"employeeId"`
	WorkerName string          `json:"workerName"`
	Kind       string          `json:"kind"`
	WBSID      uuid.UUID       `json:"wbsId"`
	WBSCode    string          `json:"wbsCode"`
	WBSName    string          `json:"wbsName"`
	Hours      decimal.Decimal `json:"hours"`
}

// Timesheet แสดงต้นทุนเป็นยอดรวมทั้งใบเท่านั้น เพราะต้นทุนรายคนหารด้วยชั่วโมงได้เป็นอัตราค่าจ้าง
type Timesheet struct {
	TimesheetSummary
	Note    string              `json:"note"`
	Version int                 `json:"version"`
	Lines   []TimesheetLine     `json:"lines"`
	CanEdit bool                `json:"canEdit"`
	Route   *approval.RouteView `json:"route"`
}

func (s *Service) GetTimesheet(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondTimesheet(w, r, http.StatusOK, id)
}

func (s *Service) respondTimesheet(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var d Timesheet
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		list, err := db.List[TimesheetSummary](ctx, tx, timesheetSQL+` WHERE t.id = $1`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return httpx.ErrNotFound
		}
		d.TimesheetSummary = list[0]
		if err := tx.QueryRow(ctx, `SELECT note, version FROM site.timesheets WHERE id = $1`, id).Scan(&d.Note, &d.Version); err != nil {
			return err
		}
		if d.Lines, err = db.List[TimesheetLine](ctx, tx, `
			SELECT k.id, k.employee_id, k.display_name, k.kind, w.id, w.code, w.name_th, l.hours
			FROM site.timesheet_lines l JOIN site.workers k ON k.id = l.worker_id JOIN project.wbs_codes w ON w.id = l.wbs_id WHERE l.timesheet_id = $1 ORDER BY k.kind, k.employee_id, w.code`, id); err != nil {
			return err
		}
		d.CanEdit = d.CreatorID == u.ID && timesheetEditable(d.Status)
		d.Route, err = approval.LatestRoute(ctx, tx, docTimesheet, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	if u.HidesCost {
		d.Cost = nil
	}
	return httpx.JSON(w, status, d)
}

func timesheetEditable(status string) bool { return status == "DRAFT" || status == "RETURNED" }

// ---- เขียนข้อมูล

type lockedTimesheet struct {
	ProjectID, Creator  uuid.UUID
	DocNo, Date, Status string
	Version             int
}

func lockTimesheet(ctx context.Context, tx pgx.Tx, id uuid.UUID) (d lockedTimesheet, err error) {
	err = tx.QueryRow(ctx, `SELECT project_id, created_by, doc_no, work_date::text, status, version FROM site.timesheets WHERE id = $1 FOR UPDATE`, id).
		Scan(&d.ProjectID, &d.Creator, &d.DocNo, &d.Date, &d.Status, &d.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		err = httpx.ErrNotFound
	}
	return d, err
}

func draftTimesheet(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, version int) (lockedTimesheet, error) {
	d, err := lockTimesheet(ctx, tx, id)
	switch {
	case err != nil:
		return d, err
	case d.Creator != u.ID:
		return d, httpx.ErrForbidden
	case d.Version != version || !timesheetEditable(d.Status):
		return d, httpx.ErrConflict
	}
	return d, nil
}

// check ตรวจรหัสและชั่วโมงรวมของแต่ละคนในวันเดียวกันจากทุกใบและทุกโครงการ
// ล็อกแถวคนงานไว้ เพื่อให้ใบที่บันทึกพร้อมกันเห็นชั่วโมงของกันและกัน
func (in *TimesheetInput) check(ctx context.Context, tx pgx.Tx, own uuid.UUID) error {
	f := valid.Fields{}
	var active bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM project.projects WHERE id = $1 AND status = 'ACTIVE')`, in.ProjectID).Scan(&active); err != nil {
		return err
	}
	f.Check(active, "projectId", "ไม่พบโครงการนี้หรือโครงการยังไม่เปิดใช้งาน")
	workers, wbs := []uuid.UUID{}, []uuid.UUID{}
	total := map[uuid.UUID]decimal.Decimal{}
	for _, l := range in.Lines {
		workers, wbs = append(workers, l.WorkerID), append(wbs, l.WBSID)
		total[l.WorkerID] = total[l.WorkerID].Add(l.Hours)
	}
	ids := func(sql string, args ...any) ([]uuid.UUID, error) {
		rows, err := tx.Query(ctx, sql, args...)
		if err != nil {
			return nil, err
		}
		return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	}
	known, err := ids(`SELECT id FROM site.workers WHERE id = ANY ($1) AND status = 'ACTIVE' ORDER BY id FOR UPDATE`, workers)
	if err != nil {
		return err
	}
	budgeted, err := ids(`SELECT wbs_id FROM cost.project_budgets WHERE project_id = $1 AND wbs_id = ANY ($2)`, in.ProjectID, wbs)
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `
		SELECT l.worker_id, sum(l.hours) FROM site.timesheet_lines l JOIN site.timesheets t ON t.id = l.timesheet_id
		WHERE t.work_date = $1 AND l.worker_id = ANY ($2) AND t.id <> $3 AND t.status NOT IN ('REJECTED','CANCELLED') GROUP BY 1`, in.WorkDate, workers, own)
	if err != nil {
		return err
	}
	other := map[uuid.UUID]decimal.Decimal{}
	var id uuid.UUID
	var hours decimal.Decimal
	if _, err := pgx.ForEachRow(rows, []any{&id, &hours}, func() error { other[id] = hours; return nil }); err != nil {
		return err
	}
	for i, l := range in.Lines {
		key := fmt.Sprintf("lines.%d.", i)
		f.Check(slices.Contains(known, l.WorkerID), key+"workerId", "ไม่พบรายชื่อนี้หรือพ้นสภาพแล้ว")
		f.Check(slices.Contains(budgeted, l.WBSID), key+"wbsId", "WBS นี้ยังไม่มี Control Budget ในโครงการ")
		f.Check(total[l.WorkerID].Add(other[l.WorkerID]).LessThanOrEqual(dayHours), key+"hours", "วันนี้บันทึกในใบอื่นแล้ว "+other[l.WorkerID].String()+" ชั่วโมง รวมแล้วเกิน 24 ชั่วโมงต่อวัน")
	}
	return f.Err()
}

func saveLines(ctx context.Context, tx pgx.Tx, id uuid.UUID, lines []TimesheetLineInput) error {
	b := &pgx.Batch{}
	b.Queue(`DELETE FROM site.timesheet_lines WHERE timesheet_id = $1`, id)
	for _, l := range lines {
		b.Queue(`INSERT INTO site.timesheet_lines (timesheet_id, worker_id, wbs_id, hours) VALUES ($1, $2, $3, $4)`, id, l.WorkerID, l.WBSID, l.Hours)
	}
	return tx.SendBatch(ctx, b).Close()
}

// คนงานคนเดียวอาจทำงานหลายโครงการในวันเดียว จึงตรวจชั่วโมงด้วย SystemScope หลังตรวจว่าโครงการอยู่ในขอบเขตของผู้ใช้
func (s *Service) CreateTimesheet(w http.ResponseWriter, r *http.Request) error {
	var in TimesheetInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if !u.Scope.Includes(in.ProjectID) {
		return httpx.Invalid(map[string]string{"projectId": "ไม่พบโครงการนี้"})
	}
	var id uuid.UUID
	err := s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (id uuid.UUID, err error) {
			if err := in.check(ctx, tx, uuid.Nil); err != nil {
				return id, err
			}
			docNo, err := db.NextDocNo(ctx, tx, "TS")
			if err != nil {
				return id, err
			}
			if err := tx.QueryRow(ctx, `INSERT INTO site.timesheets (doc_no, project_id, work_date, note, created_by) VALUES ($1, $2, $3, $4, $5) RETURNING id`, docNo, in.ProjectID, in.WorkDate, in.Note, u.ID).Scan(&id); err != nil {
				return id, err
			}
			if err := saveLines(ctx, tx, id, in.Lines); err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docTimesheet, id.String(), map[string]any{"doc_no": docNo, "work_date": in.WorkDate, "lines": len(in.Lines)})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondTimesheet(w, r, http.StatusCreated, id)
}

func (s *Service) UpdateTimesheet(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in TimesheetInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		d, err := draftTimesheet(ctx, tx, u, id, in.Version)
		if err != nil {
			return err
		}
		if !u.Scope.Includes(d.ProjectID) || in.ProjectID != d.ProjectID {
			return httpx.Invalid(map[string]string{"projectId": "เปลี่ยนโครงการไม่ได้"})
		}
		if err := in.check(ctx, tx, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE site.timesheets SET work_date = $2, note = $3, version = version + 1 WHERE id = $1`, id, in.WorkDate, in.Note); err != nil {
			return err
		}
		if err := saveLines(ctx, tx, id, in.Lines); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docTimesheet, id.String(), map[string]any{"doc_no": d.DocNo, "work_date": in.WorkDate, "lines": len(in.Lines)})
	})
	if err != nil {
		return err
	}
	return s.respondTimesheet(w, r, http.StatusOK, id)
}

func (s *Service) SubmitTimesheet(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		d, err := draftTimesheet(ctx, tx, u, id, version)
		if err != nil {
			return err
		}
		if _, err := s.costs(ctx, tx, id, d.Date); err != nil { // แจ้งคนที่ยังไม่มีอัตราก่อนถึงมือ PM
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE site.timesheets SET status = 'PENDING_L1_APPROVAL', version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docTimesheet, DocID: id, DocNo: d.DocNo, Title: "เวลาทำงานวันที่ " + d.Date, Variant: "ANY", ProjectID: &d.ProjectID, CreatedBy: u.ID})
	})
	if err != nil {
		return err
	}
	return s.respondTimesheet(w, r, http.StatusOK, id)
}

func (s *Service) CancelTimesheet(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		d, err := draftTimesheet(ctx, tx, u, id, version)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE site.timesheets SET status = 'CANCELLED', version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "CANCEL", docTimesheet, id.String(), map[string]any{"doc_no": d.DocNo})
	})
	if err != nil {
		return err
	}
	return s.respondTimesheet(w, r, http.StatusOK, id)
}

type lineCost struct {
	Line, WBS uuid.UUID
	Amount    decimal.Decimal
}

// costs ถอดรหัสอัตราค่าจ้าง ณ วันทำงานแล้วคูณชั่วโมง อัตราไม่ถูกเก็บ บันทึก log หรือส่งออกจากฟังก์ชันนี้
func (s *Service) costs(ctx context.Context, tx pgx.Tx, id uuid.UUID, date string) ([]lineCost, error) {
	type row struct {
		Line, WBS, Worker uuid.UUID
		Name              string
		Hours             decimal.Decimal
		Sealed            []byte
		KeyID             *string
	}
	rows, err := db.List[row](ctx, tx, `
		SELECT l.id, l.wbs_id, k.id, k.display_name, l.hours, r.hourly_rate_enc, r.key_id FROM site.timesheet_lines l JOIN site.workers k ON k.id = l.worker_id
		LEFT JOIN LATERAL (SELECT hourly_rate_enc, key_id FROM site.wage_rates WHERE worker_id = k.id AND effective_from <= $2 ORDER BY effective_from DESC LIMIT 1) r ON true
		WHERE l.timesheet_id = $1 ORDER BY l.wbs_id, l.id`, id, date)
	if err != nil {
		return nil, err
	}
	out, missing := []lineCost{}, []string{}
	for _, l := range rows {
		if l.KeyID == nil {
			missing = append(missing, l.Name)
			continue
		}
		plain, err := s.keys.Open(l.Sealed, *l.KeyID, l.Worker.String())
		if err != nil {
			return nil, err
		}
		rate, err := decimal.NewFromString(plain)
		if err != nil {
			return nil, errors.New("wage rate is not a number") // ไม่ใส่ค่าจริงใน error
		}
		out = append(out, lineCost{l.Line, l.WBS, rate.Mul(l.Hours).Round(2)})
	}
	if len(missing) > 0 {
		slices.Sort(missing)
		return nil, httpx.NewError(http.StatusUnprocessableEntity, "NO_WAGE_RATE", "HR ยังไม่ส่งอัตราค่าจ้างของ "+strings.Join(slices.Compact(missing), ", "))
	}
	return out, nil
}

// onTimesheetDecided คิดต้นทุนเข้า Actual ของแต่ละ WBS หลัง PM อนุมัติ (FR-6.2)
func (s *Service) onTimesheetDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, actor uuid.UUID) error {
	d, err := lockTimesheet(ctx, tx, id)
	if err != nil {
		return err
	}
	if outcome == approval.Approved {
		lines, err := s.costs(ctx, tx, id, d.Date)
		if err != nil {
			return err
		}
		posting, err := finance.PostingDate(ctx, tx, d.Date)
		if err != nil {
			return err
		}
		total := decimal.Zero
		for i, l := range lines {
			if _, err := tx.Exec(ctx, `UPDATE site.timesheet_lines SET cost_amount = $2 WHERE id = $1`, l.Line, l.Amount); err != nil {
				return err
			}
			total = total.Add(l.Amount)
			if i+1 < len(lines) && lines[i+1].WBS == l.WBS {
				continue
			}
			if _, err := cost.Post(ctx, tx, cost.Entry{ProjectID: d.ProjectID, WBSID: l.WBS, Event: "LABOR", SourceType: docTimesheet, SourceID: id, Actual: total, DocumentDate: d.Date, PostingDate: posting, By: actor}); err != nil {
				return err
			}
			total = decimal.Zero
		}
	}
	_, err = tx.Exec(ctx, `UPDATE site.timesheets SET status = $2, version = version + 1 WHERE id = $1`, id, outcome)
	return err
}

// SealRate เข้ารหัสอัตราค่าจ้างต่อชั่วโมงก่อนเก็บใน site.wage_rates ใช้โดยตัวรับข้อมูล HR (FR-7.3)
func SealRate(keys *crypt.Keyring, worker uuid.UUID, rate decimal.Decimal) (sealed []byte, keyID string) {
	return keys.Seal(rate.String(), worker.String())
}
