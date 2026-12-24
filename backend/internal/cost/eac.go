package cost

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/finance"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/valid"
)

const docEAC = "EAC"

var errPeriodClosed = httpx.NewError(http.StatusUnprocessableEntity, "PERIOD_CLOSED", "งวดนี้ปิดแล้ว")

// PositionLine คือฐานของการประมาณ EAC ราย WBS ณ สิ้นงวด
type PositionLine struct {
	WBSID       uuid.UUID       `json:"wbsId"`
	WBSCode     string          `json:"wbsCode"`
	WBSName     string          `json:"wbsName"`
	Control     decimal.Decimal `json:"control"`
	Committed   decimal.Decimal `json:"committed"`
	Uninstalled decimal.Decimal `json:"uninstalled"`
	Actual      decimal.Decimal `json:"actual"`
}

// Position คืนต้นทุนที่เข้า POC สะสมถึงสิ้นงวด: Actual ทั้งหมดหักรายการ exclude_from_poc และรายการที่ลงบัญชีหลังงวด (FR-5.2)
// Uninstalled อยู่คนละถังจึงไม่ถูกนับ
func Position(ctx context.Context, tx pgx.Tx, project uuid.UUID, period string) ([]PositionLine, error) {
	return db.List[PositionLine](ctx, tx, `
		SELECT w.id, w.code, w.name_th, b.control_budget, b.committed, b.uninstalled,
		  b.actual - coalesce((SELECT sum(l.delta_actual) FROM cost.budget_ledger l
		    WHERE l.project_id = b.project_id AND l.wbs_id = b.wbs_id AND (l.exclude_from_poc OR l.posting_date >= $2::date)), 0)
		FROM cost.project_budgets b JOIN project.wbs_codes w ON w.id = b.wbs_id WHERE b.project_id = $1 ORDER BY w.code`, project, finance.PeriodEnd(period))
}

// POCCost คือผลรวมของ Position
func POCCost(ctx context.Context, tx pgx.Tx, project uuid.UUID, period string) (total decimal.Decimal, err error) {
	lines, err := Position(ctx, tx, project, period)
	for _, l := range lines {
		total = total.Add(l.Actual)
	}
	return total, err
}

type EACSummary struct {
	ID          uuid.UUID       `json:"id"`
	DocNo       string          `json:"docNo"`
	ProjectID   uuid.UUID       `json:"projectId"`
	ProjectCode string          `json:"projectCode"`
	ProjectName string          `json:"projectName"`
	Period      string          `json:"period"`
	Actual      decimal.Decimal `json:"actual"`
	ToComplete  decimal.Decimal `json:"toComplete"`
	Total       decimal.Decimal `json:"total"`
	Control     decimal.Decimal `json:"control"`
	Status      string          `json:"status"`
	CreatedBy   string          `json:"createdBy"`
	CreatedAt   time.Time       `json:"createdAt"`
	CreatorID   uuid.UUID       `json:"-"`
	Note        string          `json:"note"`
	Version     int             `json:"version"`
}

const eacSQL = `
	SELECT e.id, e.doc_no, p.id, p.code, p.name, e.period::text, x.actual, x.etc, x.actual + x.etc,
	  coalesce((SELECT sum(control_budget) FROM cost.project_budgets b WHERE b.project_id = e.project_id), 0), e.status, u.display_name, e.created_at, e.created_by, e.note, e.version
	FROM cost.eac_reviews e JOIN project.projects p ON p.id = e.project_id JOIN iam.users u ON u.id = e.created_by
	CROSS JOIN LATERAL (SELECT coalesce(sum(actual_to_date), 0) AS actual, coalesce(sum(estimate_to_complete), 0) AS etc FROM cost.eac_lines l WHERE l.eac_id = e.id) x`

func (s *Service) ListEACs(w http.ResponseWriter, r *http.Request) error {
	var out []EACSummary
	err := s.db.InTx(r.Context(), auth.Current(r.Context()).Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[EACSummary](r.Context(), tx, eacSQL+` ORDER BY e.period DESC, p.code LIMIT 500`)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// GetPosition คืนต้นทุนถึงสิ้นงวดให้ผู้จัดทำใช้ประมาณงานที่เหลือ
func (s *Service) GetPosition(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	period := r.URL.Query().Get("period")
	if !finance.ValidPeriod(period) {
		return httpx.Invalid(map[string]string{"period": "เลือกเดือนที่ไม่เกินเดือนปัจจุบัน"})
	}
	var out []PositionLine
	err = s.db.InTx(r.Context(), auth.Current(r.Context()).Scope, func(tx pgx.Tx) (err error) {
		out, err = Position(r.Context(), tx, id, period)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

type EACLine struct {
	PositionLine
	ToComplete decimal.Decimal `json:"toComplete"`
	Total      decimal.Decimal `json:"total"`
	Note       string          `json:"note"`
}

type EAC struct {
	EACSummary
	Lines         []EACLine           `json:"lines"`
	ContractValue *decimal.Decimal    `json:"contractValue"`
	PreviousTotal *decimal.Decimal    `json:"previousTotal"`
	CanEdit       bool                `json:"canEdit"`
	Route         *approval.RouteView `json:"route"`
}

func (s *Service) GetEAC(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondEAC(w, r, http.StatusOK, id)
}

func (s *Service) respondEAC(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var d EAC
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		list, err := db.List[EACSummary](ctx, tx, eacSQL+` WHERE e.id = $1`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return httpx.ErrNotFound
		}
		d.EACSummary = list[0]
		rows, err := tx.Query(ctx, `
			SELECT w.id, w.code, w.name_th, coalesce(b.control_budget, 0), coalesce(b.committed, 0), coalesce(b.uninstalled, 0), l.actual_to_date, l.estimate_to_complete, coalesce(l.note, '')
			FROM cost.eac_lines l JOIN project.wbs_codes w ON w.id = l.wbs_id LEFT JOIN cost.project_budgets b ON b.project_id = $2 AND b.wbs_id = l.wbs_id
			WHERE l.eac_id = $1 ORDER BY w.code`, id, d.ProjectID)
		if err != nil {
			return err
		}
		d.Lines, err = pgx.AppendRows([]EACLine{}, rows, func(row pgx.CollectableRow) (l EACLine, err error) {
			err = row.Scan(&l.WBSID, &l.WBSCode, &l.WBSName, &l.Control, &l.Committed, &l.Uninstalled, &l.Actual, &l.ToComplete, &l.Note)
			l.Total = l.Actual.Add(l.ToComplete)
			return l, err
		})
		if err != nil {
			return err
		}
		if d.ContractValue, err = ContractValue(ctx, tx, d.ProjectID); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `
			SELECT (SELECT sum(l.actual_to_date + l.estimate_to_complete) FROM cost.eac_lines l WHERE l.eac_id =
			  (SELECT id FROM cost.eac_reviews WHERE project_id = $1 AND period < $2 AND status = 'APPROVED' ORDER BY period DESC LIMIT 1))`, d.ProjectID, d.Period).Scan(&d.PreviousTotal); err != nil {
			return err
		}
		closed, err := finance.Closed(ctx, tx, d.Period)
		if err != nil {
			return err
		}
		d.CanEdit = d.CreatorID == u.ID && d.Status != "PENDING_APPROVAL" && !closed
		d.Route, err = approval.LatestRoute(ctx, tx, docEAC, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, status, d)
}

// ContractValue คือมูลค่าสัญญาที่ใช้รับรู้รายได้: สัญญาเดิม VO ที่ลูกค้าอนุมัติ และประมาณการที่ผ่าน TOA #21 ว่างเมื่อยังไม่มีสัญญาที่อนุมัติ
func ContractValue(ctx context.Context, tx pgx.Tx, project uuid.UUID) (value *decimal.Decimal, err error) {
	err = tx.QueryRow(ctx, `
		SELECT (SELECT c.original_value + c.approved_vo_value + coalesce((SELECT sum(v.variable_consideration_estimate) FROM cost.variation_orders v
		    WHERE v.project_id = c.project_id AND v.status = 'UNAPPROVED_CLAIM' AND v.estimate_approved), 0)
		  FROM project.client_contracts c WHERE c.project_id = $1 AND c.status = 'APPROVED_LOCKED')`, project).Scan(&value)
	return value, err
}

type EACLineInput struct {
	WBSID      uuid.UUID       `json:"wbsId"`
	ToComplete decimal.Decimal `json:"toComplete"`
	Note       string          `json:"note"`
}

type EACInput struct {
	ProjectID uuid.UUID      `json:"projectId"`
	Period    string         `json:"period"`
	Note      string         `json:"note"`
	Lines     []EACLineInput `json:"lines"`
	Version   int            `json:"version"`
}

func readEAC(w http.ResponseWriter, r *http.Request) (in EACInput, err error) {
	if err = httpx.Decode(w, r, &in); err != nil {
		return in, err
	}
	f := valid.Fields{}
	f.Check(finance.ValidPeriod(in.Period), "period", "เลือกเดือนที่ไม่เกินเดือนปัจจุบัน")
	in.Note = strings.TrimSpace(in.Note)
	f.Check(len([]rune(in.Note)) <= 500, "note", "ข้อความยาวเกิน 500 ตัวอักษร")
	for i := range in.Lines {
		l, key := &in.Lines[i], fmt.Sprintf("lines.%d.", i)
		l.Note = strings.TrimSpace(l.Note)
		f.Check(valid.Decimal(l.ToComplete, 2), key+"toComplete", "ต้องไม่ติดลบและมีทศนิยมไม่เกิน 2 ตำแหน่ง")
		f.Check(len([]rune(l.Note)) <= 500, key+"note", "ข้อความยาวเกิน 500 ตัวอักษร")
	}
	return in, f.Err()
}

// saveEACLines เก็บต้นทุนถึงสิ้นงวดจากระบบคู่กับประมาณการของผู้จัดทำ ทุก WBS ที่มีงบต้องมีประมาณการ
func saveEACLines(ctx context.Context, tx pgx.Tx, id, project uuid.UUID, period string, lines []EACLineInput) error {
	position, err := Position(ctx, tx, project, period)
	if err != nil {
		return err
	}
	if len(position) == 0 {
		return httpx.Invalid(map[string]string{"projectId": "โครงการนี้ยังไม่มี BOQ ที่อนุมัติ"})
	}
	given := map[uuid.UUID]EACLineInput{}
	for _, l := range lines {
		given[l.WBSID] = l
	}
	if len(given) != len(lines) || len(lines) != len(position) {
		return httpx.Invalid(map[string]string{"lines": "ต้องประมาณต้นทุนครบทุก WBS ที่มีงบ โปรดโหลดหน้าใหม่"})
	}
	if _, err := tx.Exec(ctx, `DELETE FROM cost.eac_lines WHERE eac_id = $1`, id); err != nil {
		return err
	}
	b := &pgx.Batch{}
	for _, p := range position {
		l, ok := given[p.WBSID]
		if !ok {
			return httpx.Invalid(map[string]string{"lines": "ต้องประมาณต้นทุนครบทุก WBS ที่มีงบ โปรดโหลดหน้าใหม่"})
		}
		b.Queue(`INSERT INTO cost.eac_lines (eac_id, wbs_id, actual_to_date, estimate_to_complete, note) VALUES ($1, $2, $3, $4, nullif($5, ''))`, id, p.WBSID, p.Actual, l.ToComplete, l.Note)
	}
	return tx.SendBatch(ctx, b).Close()
}

func (s *Service) CreateEAC(w http.ResponseWriter, r *http.Request) error {
	in, err := readEAC(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var id uuid.UUID
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (id uuid.UUID, err error) {
			if closed, err := finance.Closed(ctx, tx, in.Period); err != nil || closed {
				return id, cmpErr(err, errPeriodClosed)
			}
			docNo, err := db.NextDocNo(ctx, tx, "EAC")
			if err != nil {
				return id, err
			}
			err = tx.QueryRow(ctx, `INSERT INTO cost.eac_reviews (doc_no, project_id, period, note, created_by) SELECT $1, id, $3, $4, $5 FROM project.projects WHERE id = $2 RETURNING id`,
				docNo, in.ProjectID, in.Period, in.Note, u.ID).Scan(&id)
			if errors.Is(err, pgx.ErrNoRows) {
				return id, httpx.Invalid(map[string]string{"projectId": "โปรดเลือกโครงการ"})
			}
			if db.Violates(err, "eac_reviews_project_id_period_key") {
				return id, httpx.Invalid(map[string]string{"period": "โครงการนี้มี EAC ของเดือนนี้แล้ว"})
			}
			if err != nil {
				return id, err
			}
			if err := saveEACLines(ctx, tx, id, in.ProjectID, in.Period, in.Lines); err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docEAC, id.String(), map[string]any{"doc_no": docNo, "period": in.Period})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondEAC(w, r, http.StatusCreated, id)
}

// cmpErr คืน err ถ้ามี ไม่เช่นนั้นคืน fallback
func cmpErr(err, fallback error) error {
	if err != nil {
		return err
	}
	return fallback
}

type lockedEAC struct {
	DocNo, Status, Period string
	ProjectID, Creator    uuid.UUID
	Version               int
}

func editableEAC(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, version int) (e lockedEAC, err error) {
	err = tx.QueryRow(ctx, `SELECT doc_no, status, period::text, project_id, created_by, version FROM cost.eac_reviews WHERE id = $1 FOR UPDATE`, id).
		Scan(&e.DocNo, &e.Status, &e.Period, &e.ProjectID, &e.Creator, &e.Version)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return e, httpx.ErrNotFound
	case err != nil:
		return e, err
	case e.Creator != u.ID:
		return e, httpx.ErrForbidden
	case e.Version != version || e.Status == "PENDING_APPROVAL":
		return e, httpx.ErrConflict
	}
	closed, err := finance.Closed(ctx, tx, e.Period)
	if closed {
		return e, errPeriodClosed
	}
	return e, err
}

// UpdateEAC แก้ EAC ที่อนุมัติแล้วได้จนกว่างวดจะปิด โดยกลับเป็นฉบับร่างและต้องอนุมัติใหม่ก่อนรัน POC
func (s *Service) UpdateEAC(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	in, err := readEAC(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		e, err := editableEAC(ctx, tx, u, id, in.Version)
		if err != nil {
			return err
		}
		if err := saveEACLines(ctx, tx, id, e.ProjectID, e.Period, in.Lines); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE cost.eac_reviews SET status = CASE status WHEN 'RETURNED' THEN status ELSE 'DRAFT' END, note = $2, version = version + 1 WHERE id = $1`, id, in.Note); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docEAC, id.String(), map[string]any{"doc_no": e.DocNo, "was": e.Status})
	})
	if err != nil {
		return err
	}
	return s.respondEAC(w, r, http.StatusOK, id)
}

func (s *Service) SubmitEAC(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		e, err := editableEAC(ctx, tx, u, id, version)
		if err != nil {
			return err
		}
		if e.Status != "DRAFT" && e.Status != "RETURNED" {
			return httpx.ErrConflict
		}
		// ต้นทุนอาจลงเพิ่มหลังบันทึกร่าง จึงอ่านใหม่ให้ผู้อนุมัติเห็นยอดล่าสุด
		position, err := Position(ctx, tx, e.ProjectID, e.Period)
		if err != nil {
			return err
		}
		b := &pgx.Batch{}
		for _, p := range position {
			b.Queue(`UPDATE cost.eac_lines SET actual_to_date = $3 WHERE eac_id = $1 AND wbs_id = $2`, id, p.WBSID, p.Actual)
		}
		if err := tx.SendBatch(ctx, b).Close(); err != nil {
			return err
		}
		var lines int
		var total decimal.Decimal
		if err := tx.QueryRow(ctx, `SELECT count(*), coalesce(sum(actual_to_date + estimate_to_complete), 0) FROM cost.eac_lines WHERE eac_id = $1`, id).Scan(&lines, &total); err != nil {
			return err
		}
		if lines != len(position) {
			return httpx.Invalid(map[string]string{"lines": "มี WBS ใหม่หลังบันทึกร่าง โปรดแก้ไข EAC ให้ครบทุก WBS"})
		}
		if total.Sign() <= 0 {
			return httpx.Invalid(map[string]string{"lines": "EAC รวมต้องมากกว่า 0"})
		}
		if _, err := tx.Exec(ctx, `UPDATE cost.eac_reviews SET status = 'PENDING_APPROVAL', version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docEAC, DocID: id, DocNo: e.DocNo, Title: "ทบทวน EAC งวด " + e.Period[:7], Variant: "ANY",
			ProjectID: &e.ProjectID, Amount: total, RoutedAmount: total, CreatedBy: u.ID})
	})
	if err != nil {
		return err
	}
	return s.respondEAC(w, r, http.StatusOK, id)
}

func (s *Service) onEACDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, _ uuid.UUID) error {
	_, err := tx.Exec(ctx, `UPDATE cost.eac_reviews SET status = $2, version = version + 1 WHERE id = $1`, id, outcome)
	return err
}
