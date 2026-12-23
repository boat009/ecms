package cost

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
	"ecms/backend/internal/finance"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/notify"
	"ecms/backend/internal/platform/valid"
)

const (
	docVO      = "VO"
	docVOClaim = "UNAPPROVED_VO"
	docRework  = "REWORK"
	ruleLoss   = "REWORK_LOSS"

	voAddition = "ADDITION"
	voOmission = "OMISSION"
	voRework   = "REWORK"
)

var errNoContract = httpx.NewError(http.StatusUnprocessableEntity, "NO_CONTRACT", "โครงการนี้ยังไม่มีสัญญาลูกค้าที่อนุมัติแล้ว จึงปรับมูลค่าสัญญาไม่ได้")

// VOLineInput จำนวนเงินเป็นค่าบวกเสมอ งานลด (OMISSION) ระบบใส่เครื่องหมายลบให้
type VOLineInput struct {
	WBSID       uuid.UUID       `json:"wbsId"`
	Description string          `json:"description"`
	Selling     decimal.Decimal `json:"selling"`
	Control     decimal.Decimal `json:"control"`
}

type VOInput struct {
	ProjectID    uuid.UUID     `json:"projectId"`
	Kind         string        `json:"kind"`
	Reason       string        `json:"reason"`
	DeliveryDays int           `json:"deliveryDays"`
	Lines        []VOLineInput `json:"lines"`
	Version      int           `json:"version"`
}

func (in *VOInput) validate(hidesCost bool) error {
	f := valid.Fields{}
	f.Check(in.ProjectID != uuid.Nil, "projectId", "โปรดเลือกโครงการ")
	f.Check(slices.Contains([]string{voAddition, voOmission, voRework}, in.Kind), "kind", "โปรดเลือกประเภท")
	f.Text(&in.Reason, "reason", "โปรดระบุเหตุผล")
	if in.Kind == voRework {
		in.DeliveryDays = 0
	}
	f.Check(in.DeliveryDays >= -3650 && in.DeliveryDays <= 3650, "deliveryDays", "จำนวนวันไม่ถูกต้อง")
	f.Check(len(in.Lines) > 0 && len(in.Lines) <= 200, "lines", "ต้องมี 1 ถึง 200 รายการ")
	for i := range in.Lines {
		l, key := &in.Lines[i], fmt.Sprintf("lines.%d.", i)
		f.Check(l.WBSID != uuid.Nil, key+"wbsId", "โปรดเลือก WBS")
		f.Text(&l.Description, key+"description", "โปรดระบุรายละเอียดงาน")
		if hidesCost || in.Kind == voRework {
			l.Selling = decimal.Zero
		}
		if hidesCost {
			l.Control = decimal.Zero
		}
		f.Check(valid.Decimal(l.Selling, 2), key+"selling", "ต้องไม่ติดลบและมีทศนิยมไม่เกิน 2 ตำแหน่ง")
		f.Check(valid.Decimal(l.Control, 2), key+"control", "ต้องไม่ติดลบและมีทศนิยมไม่เกิน 2 ตำแหน่ง")
	}
	return f.Err()
}

// ---- อ่านข้อมูล

type VOSummary struct {
	ID               uuid.UUID        `json:"id"`
	DocNo            string           `json:"docNo"`
	ProjectID        uuid.UUID        `json:"projectId"`
	ProjectCode      string           `json:"projectCode"`
	ProjectName      string           `json:"projectName"`
	Kind             string           `json:"kind"`
	Reason           string           `json:"reason"`
	Selling          *decimal.Decimal `json:"selling"`
	Control          *decimal.Decimal `json:"control"`
	DeliveryDays     int              `json:"deliveryDays"`
	Estimate         *decimal.Decimal `json:"estimate"`
	EstimateApproved bool             `json:"estimateApproved"`
	Status           string           `json:"status"`
	CreatedBy        string           `json:"createdBy"`
	CreatedAt        time.Time        `json:"createdAt"`
	CreatorID        uuid.UUID        `json:"-"`
	Priced           bool             `json:"-"` // ผู้สร้างเห็นต้นทุนหรือไม่ ใบที่หน้างานขอต้องให้ QS ใส่ราคาต่อ
}

const voSQL = `
	SELECT v.id, v.doc_no, p.id, p.code, p.name, v.kind, v.reason, v.selling_amount, CASE WHEN v.kind = 'REWORK' THEN v.loss_amount ELSE (SELECT sum(control_delta) FROM cost.vo_lines WHERE vo_id = v.id) END,
	  v.delivery_days, v.variable_consideration_estimate, v.estimate_approved, v.status, u.display_name, v.created_at, v.created_by,
	  NOT (SELECT bool_and(r.hides_cost) FROM iam.user_roles ur JOIN iam.roles r ON r.code = ur.role_code WHERE ur.user_id = v.created_by)
	FROM cost.variation_orders v JOIN project.projects p ON p.id = v.project_id JOIN iam.users u ON u.id = v.created_by`

func (v *VOSummary) hide() { v.Selling, v.Control, v.Estimate = nil, nil, nil }

// ListVOs ผู้ที่มีแค่สิทธิ์สร้าง (วิศวกรสนามและโฟร์แมน) เห็นเฉพาะใบของตนเองและไม่เห็นยอดเงิน
func (s *Service) ListVOs(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	if !u.Can("vo", "READ") && !u.Can("vo", "CREATE") {
		return httpx.ErrForbidden
	}
	var out []VOSummary
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[VOSummary](ctx, tx, voSQL+` WHERE $1 OR v.created_by = $2 ORDER BY v.created_at DESC, v.id LIMIT 300`, u.Can("vo", "READ"), u.ID)
		return err
	})
	if err != nil {
		return err
	}
	if u.HidesCost {
		for i := range out {
			out[i].hide()
		}
	}
	return httpx.JSON(w, http.StatusOK, out)
}

type VOLine struct {
	WBSID       uuid.UUID        `json:"wbsId"`
	WBSCode     string           `json:"wbsCode"`
	WBSName     string           `json:"wbsName"`
	Description string           `json:"description"`
	Selling     *decimal.Decimal `json:"selling"`
	Control     *decimal.Decimal `json:"control"`
}

// VOBudget คือผลต่อ Control Budget ของแต่ละ WBS Spent คือ Committed + Uninstalled + Actual
type VOBudget struct {
	WBSCode string          `json:"wbsCode"`
	WBSName string          `json:"wbsName"`
	Control decimal.Decimal `json:"control"`
	Spent   decimal.Decimal `json:"spent"`
	After   decimal.Decimal `json:"after"`
}

type VO struct {
	VOSummary
	ClaimBasis      *string             `json:"claimBasis"`
	ClientReference *string             `json:"clientReference"`
	ClientDecidedOn *string             `json:"clientDecidedOn"`
	ClientNote      *string             `json:"clientNote"`
	Version         int                 `json:"version"`
	Lines           []VOLine            `json:"lines"`
	Budget          []VOBudget          `json:"budget"`
	Actions         []string            `json:"actions"`
	Route           *approval.RouteView `json:"route"`
	ClaimRoute      *approval.RouteView `json:"claimRoute"`
}

func (s *Service) GetVO(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondVO(w, r, http.StatusOK, id)
}

func (s *Service) respondVO(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	v := VO{Budget: []VOBudget{}}
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		list, err := db.List[VOSummary](ctx, tx, voSQL+` WHERE v.id = $1`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 || !u.Can("vo", "READ") && list[0].CreatorID != u.ID {
			return httpx.ErrNotFound
		}
		v.VOSummary = list[0]
		if err := tx.QueryRow(ctx, `SELECT claim_basis, client_reference, client_decided_on::text, client_note, version FROM cost.variation_orders WHERE id = $1`, id).
			Scan(&v.ClaimBasis, &v.ClientReference, &v.ClientDecidedOn, &v.ClientNote, &v.Version); err != nil {
			return err
		}
		if v.Lines, err = db.List[VOLine](ctx, tx, `
			SELECT w.id, w.code, w.name_th, l.description, l.selling_delta, l.control_delta FROM cost.vo_lines l JOIN project.wbs_codes w ON w.id = l.wbs_id WHERE l.vo_id = $1 ORDER BY l.line_no`, id); err != nil {
			return err
		}
		if !u.HidesCost && v.Kind != voRework && !slices.Contains([]string{"CLIENT_APPROVED", "CLIENT_REJECTED", "REJECTED", "CANCELLED"}, v.Status) {
			if v.Budget, err = db.List[VOBudget](ctx, tx, `
				SELECT w.code, w.name_th, coalesce(b.control_budget, 0), coalesce(b.committed + b.uninstalled + b.actual, 0), coalesce(b.control_budget, 0) + l.delta
				FROM (SELECT wbs_id, sum(control_delta) AS delta FROM cost.vo_lines WHERE vo_id = $1 GROUP BY 1) l JOIN project.wbs_codes w ON w.id = l.wbs_id
				LEFT JOIN cost.project_budgets b ON b.wbs_id = l.wbs_id AND b.project_id = $2 ORDER BY w.code`, id, v.ProjectID); err != nil {
				return err
			}
		}
		docType := docVO
		if v.Kind == voRework {
			docType = docRework
		}
		if v.Route, err = approval.LatestRoute(ctx, tx, docType, id, u.ID); err != nil {
			return err
		}
		if v.ClaimRoute, err = approval.LatestRoute(ctx, tx, docVOClaim, id, u.ID); err != nil {
			return err
		}
		v.Actions = v.actions(u)
		return nil
	})
	if err != nil {
		return err
	}
	if u.HidesCost {
		v.hide()
		for i := range v.Lines {
			v.Lines[i].Selling, v.Lines[i].Control = nil, nil
		}
	}
	return httpx.JSON(w, status, v)
}

// canEditVO ผู้สร้างแก้ใบของตนเองได้ ใบที่หน้างานขอโดยไม่มีราคาให้ผู้มีสิทธิ์แก้ไข (Senior QS) ใส่ราคาและส่งต่อ
// ใบของผู้ที่เห็นต้นทุนแก้ได้เฉพาะเจ้าของ ผู้อนุมัติจึงไม่มีทางอนุมัติใบที่ตนเองสร้าง
func canEditVO(u *auth.User, creator uuid.UUID, priced bool) bool {
	return u.ID == creator || !priced && u.Can("vo", "UPDATE")
}

// managesClient คือผู้ติดต่อลูกค้าเรื่อง VO: ผู้มีสิทธิ์แก้ไข VO หรือ PM
func managesClient(u *auth.User) bool { return u.Can("vo", "UPDATE") || u.HasRole("PM") }

func (v *VO) actions(u *auth.User) []string {
	out := []string{}
	switch v.Status {
	case "DRAFT", "RETURNED":
		if canEditVO(u, v.CreatorID, v.Priced) {
			out = append(out, "EDIT", "CANCEL")
			if !u.HidesCost {
				out = append(out, "SUBMIT")
			}
		}
	case "SUBMITTED_TO_CLIENT", "UNAPPROVED_CLAIM":
		if managesClient(u) {
			out = append(out, "CLIENT_DECISION")
			if v.Kind == voAddition && (v.ClaimRoute == nil || v.ClaimRoute.Status != "PENDING") {
				out = append(out, "CLAIM")
			}
		}
	}
	return out
}

// ---- เขียนข้อมูล

type lockedVO struct {
	ID, ProjectID, Creator uuid.UUID
	DocNo, Kind, Status    string
	Reason                 string
	Selling, Loss          decimal.Decimal
	DeliveryDays, Version  int
	Priced                 bool
	Lines                  []voLine // รวมตาม WBS เรียงตามลำดับล็อก
}

type voLine struct {
	WBSID   uuid.UUID
	Control decimal.Decimal
}

func lockVO(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*lockedVO, error) {
	v := &lockedVO{ID: id}
	err := tx.QueryRow(ctx, `
		SELECT v.project_id, v.created_by, v.doc_no, v.kind, v.status, v.reason, v.selling_amount, v.loss_amount, v.delivery_days, v.version,
		  NOT (SELECT bool_and(r.hides_cost) FROM iam.user_roles ur JOIN iam.roles r ON r.code = ur.role_code WHERE ur.user_id = v.created_by)
		FROM cost.variation_orders v WHERE v.id = $1 FOR UPDATE`, id).
		Scan(&v.ProjectID, &v.Creator, &v.DocNo, &v.Kind, &v.Status, &v.Reason, &v.Selling, &v.Loss, &v.DeliveryDays, &v.Version, &v.Priced)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	v.Lines, err = db.List[voLine](ctx, tx, `SELECT wbs_id, sum(control_delta) FROM cost.vo_lines WHERE vo_id = $1 GROUP BY 1 ORDER BY 1`, id)
	return v, err
}

func openVO(ctx context.Context, tx pgx.Tx, id uuid.UUID, version int, statuses ...string) (*lockedVO, error) {
	v, err := lockVO(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if v.Version != version || !slices.Contains(statuses, v.Status) {
		return nil, httpx.ErrConflict
	}
	return v, nil
}

func (v *lockedVO) setStatus(ctx context.Context, tx pgx.Tx, status string) error {
	_, err := tx.Exec(ctx, `UPDATE cost.variation_orders SET status = $2, version = version + 1 WHERE id = $1`, v.ID, status)
	return err
}

func (s *Service) CreateVO(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var in VOInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(u.HidesCost); err != nil {
		return err
	}
	var id uuid.UUID
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (id uuid.UUID, err error) {
			var active bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM project.projects WHERE id = $1 AND status = 'ACTIVE')`, in.ProjectID).Scan(&active); err != nil {
				return id, err
			}
			if !active {
				return id, httpx.Invalid(map[string]string{"projectId": "ไม่พบโครงการนี้หรือโครงการยังไม่เปิดใช้งาน"})
			}
			docNo, err := db.NextDocNo(ctx, tx, "VO")
			if err != nil {
				return id, err
			}
			if err := tx.QueryRow(ctx, `
				INSERT INTO cost.variation_orders (doc_no, project_id, kind, selling_amount, reason, exclude_from_poc, created_by) VALUES ($1, $2, $3, 0, $4, $3 = 'REWORK', $5) RETURNING id`,
				docNo, in.ProjectID, in.Kind, in.Reason, u.ID).Scan(&id); err != nil {
				return id, err
			}
			if err := saveVO(ctx, tx, id, in); err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docVO, id.String(), map[string]any{"doc_no": docNo, "kind": in.Kind})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondVO(w, r, http.StatusCreated, id)
}

func saveVO(ctx context.Context, tx pgx.Tx, id uuid.UUID, in VOInput) error {
	f := valid.Fields{}
	selling, control := decimal.Zero, decimal.Zero
	for i, l := range in.Lines {
		var budgeted, known bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM cost.project_budgets WHERE project_id = $1 AND wbs_id = $2), EXISTS (SELECT 1 FROM project.wbs_codes WHERE id = $2)`, in.ProjectID, l.WBSID).Scan(&budgeted, &known); err != nil {
			return err
		}
		// งานเพิ่มเปิด WBS ใหม่ในโครงการได้
		f.Check(budgeted || known && in.Kind == voAddition, fmt.Sprintf("lines.%d.wbsId", i), "WBS นี้ยังไม่มี Control Budget ในโครงการ")
		selling, control = selling.Add(l.Selling), control.Add(l.Control)
	}
	f.Check(valid.Decimal(selling, 2) && valid.Decimal(control, 2), "lines", "ยอดรวมสูงเกินไป")
	if err := f.Err(); err != nil {
		return err
	}
	loss, sign := decimal.Zero, decimal.NewFromInt(1)
	switch in.Kind {
	case voRework:
		loss = control
	case voOmission:
		sign = decimal.NewFromInt(-1)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE cost.variation_orders SET reason = $2, delivery_days = $3, selling_amount = $4, loss_amount = $5, version = version + 1 WHERE id = $1`,
		id, in.Reason, in.DeliveryDays, selling.Mul(sign), loss); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM cost.vo_lines WHERE vo_id = $1`, id); err != nil {
		return err
	}
	for i, l := range in.Lines {
		if _, err := tx.Exec(ctx, `INSERT INTO cost.vo_lines (vo_id, line_no, wbs_id, description, selling_delta, control_delta) VALUES ($1, $2, $3, $4, $5, $6)`,
			id, i+1, l.WBSID, l.Description, l.Selling.Mul(sign), l.Control.Mul(sign)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) UpdateVO(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var in VOInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(u.HidesCost); err != nil {
		return err
	}
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		v, err := openVO(ctx, tx, id, in.Version, "DRAFT", "RETURNED")
		if err != nil {
			return err
		}
		if !canEditVO(u, v.Creator, v.Priced) {
			return httpx.ErrForbidden
		}
		if in.ProjectID != v.ProjectID || in.Kind != v.Kind {
			return httpx.Invalid(map[string]string{"kind": "เปลี่ยนโครงการหรือประเภทไม่ได้"})
		}
		if err := saveVO(ctx, tx, id, in); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docVO, id.String(), map[string]any{"doc_no": v.DocNo})
	})
	if err != nil {
		return err
	}
	return s.respondVO(w, r, http.StatusOK, id)
}

func (s *Service) CancelVO(w http.ResponseWriter, r *http.Request) error {
	return s.actOnVO(w, r, func(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, version int) error {
		v, err := openVO(ctx, tx, id, version, "DRAFT", "RETURNED")
		if err != nil {
			return err
		}
		if !canEditVO(u, v.Creator, v.Priced) {
			return httpx.ErrForbidden
		}
		if err := v.setStatus(ctx, tx, "CANCELLED"); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "CANCEL", docVO, id.String(), map[string]any{"doc_no": v.DocNo})
	})
}

func (s *Service) actOnVO(w http.ResponseWriter, r *http.Request, act func(context.Context, pgx.Tx, *auth.User, uuid.UUID, int) error) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error { return act(ctx, tx, u, id, version) }); err != nil {
		return err
	}
	return s.respondVO(w, r, http.StatusOK, id)
}

// SubmitVO งานเพิ่ม-ลดใช้ TOA #9 ส่วนงานแก้ใช้ TOA #10
func (s *Service) SubmitVO(w http.ResponseWriter, r *http.Request) error {
	return s.actOnVO(w, r, func(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, version int) error {
		v, err := openVO(ctx, tx, id, version, "DRAFT", "RETURNED")
		if err != nil {
			return err
		}
		if !canEditVO(u, v.Creator, v.Priced) || u.HidesCost {
			return httpx.ErrForbidden
		}
		control := decimal.Zero
		for _, l := range v.Lines {
			control = control.Add(l.Control)
		}
		if v.Kind == voRework && v.Loss.IsZero() || v.Kind != voRework && v.Selling.IsZero() && control.IsZero() {
			return httpx.Invalid(map[string]string{"lines": "โปรดใส่มูลค่าก่อนส่งอนุมัติ"})
		}
		if v.Kind == voOmission {
			if err := v.checkOmission(ctx, tx); err != nil {
				return err
			}
		}
		if err := v.setStatus(ctx, tx, "PENDING_INTERNAL_APPROVAL"); err != nil {
			return err
		}
		in := approval.Submission{DocType: docVO, DocID: id, DocNo: v.DocNo, Title: v.Reason, Variant: "NO_DELIVERY_IMPACT", ProjectID: &v.ProjectID, Amount: v.Selling, RoutedAmount: v.Selling, CreatedBy: u.ID}
		if v.Selling.IsZero() { // ลูกค้าไม่จ่ายเพิ่ม แต่ต้นทุนเปลี่ยน ใช้ยอดต้นทุนเลือกเส้นทาง
			in.RoutedAmount = control
		}
		if v.DeliveryDays != 0 {
			in.Variant, in.Tags = "DELIVERY_IMPACT", []string{"DELIVERY_IMPACT"}
		}
		if v.Kind == voRework {
			in.DocType, in.RuleType, in.Variant, in.Amount, in.RoutedAmount = docRework, ruleLoss, "ANY", v.Loss, v.Loss
		}
		return s.approvals.Submit(ctx, tx, in)
	})
}

// checkOmission กันไม่ให้ Control Budget ใหม่ต่ำกว่ายอดที่ใช้ไปแล้ว (TC-VO-018)
func (v *lockedVO) checkOmission(ctx context.Context, tx pgx.Tx) error {
	for _, l := range v.Lines {
		b, err := Lock(ctx, tx, v.ProjectID, l.WBSID)
		if err != nil {
			return err
		}
		if l.Control.Sign() < 0 && b.Remaining().Add(l.Control).Sign() < 0 {
			return httpx.NewError(http.StatusUnprocessableEntity, "BUDGET_BELOW_SPENT",
				fmt.Sprintf("WBS %s %s ใช้งบไปแล้วมากกว่างบหลังลดอยู่ %s บาท โปรดปิดยอด PO (Short-Close) ที่ยังไม่ได้รับของก่อน", b.WBSCode, b.WBSName, b.Remaining().Add(l.Control).Abs().StringFixed(2)))
		}
	}
	return nil
}

func (s *Service) onVODecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, _ uuid.UUID) error {
	v, err := lockVO(ctx, tx, id)
	if err != nil {
		return err
	}
	if outcome != approval.Approved {
		return v.setStatus(ctx, tx, outcome)
	}
	if err := notify.User(ctx, tx, v.Creator, "VO_APPROVED", "อนุมัติภายในแล้ว ส่งให้ลูกค้าพิจารณาได้ "+v.DocNo, "/variation-orders/"+id.String()); err != nil {
		return err
	}
	return v.setStatus(ctx, tx, "SUBMITTED_TO_CLIENT")
}

// onReworkDecided ลงต้นทุนงานแก้เป็น Actual ที่ไม่นับ POC (FR-4.1 และ FR-5.2)
func (s *Service) onReworkDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, actor uuid.UUID) error {
	v, err := lockVO(ctx, tx, id)
	if err != nil {
		return err
	}
	if outcome != approval.Approved {
		return v.setStatus(ctx, tx, outcome)
	}
	today := db.Today()
	for _, l := range v.Lines {
		if _, err := Post(ctx, tx, Entry{ProjectID: v.ProjectID, WBSID: l.WBSID, Event: "REWORK", SourceType: docVO, SourceID: id, Actual: l.Control, ExcludeFromPOC: true,
			DocumentDate: today, PostingDate: today, By: actor}); err != nil {
			return err
		}
	}
	return v.setStatus(ctx, tx, "APPROVED")
}

type ClientDecisionInput struct {
	Approved  bool   `json:"approved"`
	DecidedOn string `json:"decidedOn"`
	Reference string `json:"reference"`
	Note      string `json:"note"`
	Version   int    `json:"version"`
}

// DecideVO บันทึกผลจากลูกค้า ถ้าลูกค้าอนุมัติ ระบบปรับ Control Budget มูลค่าสัญญา และวันส่งมอบพร้อมกัน
func (s *Service) DecideVO(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in ClientDecisionInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	f := valid.Fields{}
	f.Check(valid.Date(in.DecidedOn) && in.DecidedOn <= db.Today(), "decidedOn", "ต้องเป็นวันที่ไม่เกินวันนี้")
	f.Text(&in.Reference, "reference", "โปรดระบุเลขที่หนังสือหรืออีเมลอ้างอิงจากลูกค้า")
	in.Note = strings.TrimSpace(in.Note)
	f.Check(in.Approved || in.Note != "", "note", "โปรดระบุเหตุผลที่ลูกค้าไม่อนุมัติ")
	f.Check(len([]rune(in.Note)) <= 500, "note", "ข้อความยาวเกิน 500 ตัวอักษร")
	if err := f.Err(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if !managesClient(u) {
		return httpx.ErrForbidden
	}
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		v, err := openVO(ctx, tx, id, in.Version, "SUBMITTED_TO_CLIENT", "UNAPPROVED_CLAIM")
		if err != nil {
			return err
		}
		status := "CLIENT_REJECTED"
		if in.Approved {
			status = "CLIENT_APPROVED"
			if err := v.apply(ctx, tx, in.DecidedOn, u.ID); err != nil {
				return err
			}
		}
		// ลูกค้าตอบแล้ว ประมาณการ Unapproved VO จึงไม่ใช้คำนวณรายได้อีก
		if _, err := tx.Exec(ctx, `
			UPDATE cost.variation_orders SET status = $2, client_reference = $3, client_decided_on = $4, client_note = nullif($5, ''), estimate_approved = false, version = version + 1 WHERE id = $1`,
			id, status, in.Reference, in.DecidedOn, in.Note); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, status, docVO, id.String(), map[string]any{"doc_no": v.DocNo, "reference": in.Reference, "selling": v.Selling})
	})
	if err != nil {
		return err
	}
	return s.respondVO(w, r, http.StatusOK, id)
}

func (v *lockedVO) apply(ctx context.Context, tx pgx.Tx, documentDate string, actor uuid.UUID) error {
	tag, err := tx.Exec(ctx, `
		UPDATE project.client_contracts SET approved_vo_value = approved_vo_value + $2, delivery_date = delivery_date + $3::int WHERE project_id = $1 AND status = 'APPROVED_LOCKED'`,
		v.ProjectID, v.Selling, v.DeliveryDays)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return errNoContract
	}
	for _, l := range v.Lines {
		if v.Kind == voAddition {
			if _, err := tx.Exec(ctx, `INSERT INTO cost.project_budgets (project_id, wbs_id, control_budget) VALUES ($1, $2, 0) ON CONFLICT DO NOTHING`, v.ProjectID, l.WBSID); err != nil {
				return err
			}
		}
	}
	if err := v.checkOmission(ctx, tx); err != nil {
		return err
	}
	posting, err := finance.PostingDate(ctx, tx, documentDate)
	if err != nil {
		return err
	}
	for _, l := range v.Lines {
		if _, err := Post(ctx, tx, Entry{ProjectID: v.ProjectID, WBSID: l.WBSID, Event: "VO_APPROVED", SourceType: docVO, SourceID: v.ID, Control: l.Control,
			DocumentDate: documentDate, PostingDate: posting, By: actor}); err != nil {
			return err
		}
	}
	return nil
}

type ClaimInput struct {
	Estimate decimal.Decimal `json:"estimate"`
	Basis    string          `json:"basis"`
	Version  int             `json:"version"`
}

// ClaimVO ตั้งประมาณการ Unapproved VO ที่คาดว่าจะได้รับ (TFRS 15) นับเป็นรายได้ได้หลังอนุมัติตาม TOA #21 เท่านั้น
func (s *Service) ClaimVO(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in ClaimInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	f := valid.Fields{}
	f.Check(in.Estimate.Sign() > 0 && valid.Decimal(in.Estimate, 2), "estimate", "ต้องมากกว่า 0 และมีทศนิยมไม่เกิน 2 ตำแหน่ง")
	f.Text(&in.Basis, "basis", "โปรดระบุหลักฐานที่ทำให้มั่นใจว่าจะได้รับ")
	if err := f.Err(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if !managesClient(u) {
		return httpx.ErrForbidden
	}
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		v, err := openVO(ctx, tx, id, in.Version, "SUBMITTED_TO_CLIENT", "UNAPPROVED_CLAIM")
		if err != nil {
			return err
		}
		route, err := approval.LatestRoute(ctx, tx, docVOClaim, id, u.ID)
		if err != nil {
			return err
		}
		if v.Kind != voAddition || route != nil && route.Status == "PENDING" {
			return httpx.ErrConflict
		}
		if in.Estimate.GreaterThan(v.Selling) {
			return httpx.Invalid(map[string]string{"estimate": "ต้องไม่เกินมูลค่าที่เรียกร้อง " + v.Selling.StringFixed(2) + " บาท"})
		}
		if _, err := tx.Exec(ctx, `
			UPDATE cost.variation_orders SET status = 'UNAPPROVED_CLAIM', variable_consideration_estimate = $2, estimate_approved = false, claim_basis = $3, version = version + 1 WHERE id = $1`,
			id, in.Estimate, in.Basis); err != nil {
			return err
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docVOClaim, DocID: id, DocNo: v.DocNo, Title: "ประมาณการ Unapproved VO: " + v.Reason, Variant: "ANY",
			ProjectID: &v.ProjectID, Amount: in.Estimate, RoutedAmount: in.Estimate, CreatedBy: u.ID})
	})
	if err != nil {
		return err
	}
	return s.respondVO(w, r, http.StatusOK, id)
}

// onClaimDecided ถ้าลูกค้าตอบไปแล้วระหว่างรออนุมัติ ประมาณการไม่มีผลอีก
func (s *Service) onClaimDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, _ uuid.UUID) error {
	v, err := lockVO(ctx, tx, id)
	if err != nil || v.Status != "UNAPPROVED_CLAIM" {
		return err
	}
	if outcome != approval.Approved {
		return v.setStatus(ctx, tx, "SUBMITTED_TO_CLIENT")
	}
	_, err = tx.Exec(ctx, `UPDATE cost.variation_orders SET estimate_approved = true, version = version + 1 WHERE id = $1`, id)
	return err
}
