package subcon

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/cost"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/valid"
)

const (
	docContract  = "SUBCON_CONTRACT"
	docIPC       = "SUBCON_IPC"
	docRetention = "RETENTION_RELEASE"
)

type Service struct {
	db        *db.DB
	approvals *approval.Service
}

func NewService(d *db.DB, a *approval.Service) *Service {
	s := &Service{db: d, approvals: a}
	a.Handle(docContract, s.onContractDecided)
	a.Handle(docIPC, s.onIPCDecided)
	a.Handle(docRetention, s.onRetentionDecided)
	return s
}

var (
	errSoD03     = httpx.NewError(http.StatusForbidden, "SOD_03", "ผู้ที่เคยแก้บัญชีธนาคารของคู่ค้ารายนี้ทำสัญญากับคู่ค้ารายเดียวกันไม่ได้")
	errCertified = httpx.NewError(http.StatusConflict, "CONTRACT_CERTIFIED", "สัญญานี้มีการเบิกงวดแล้วจึงยกเลิกไม่ได้ โปรดใช้คำสั่งปิดยอด (Short-Close) แทน")
	errUnbilled  = httpx.NewError(http.StatusConflict, "CONTRACT_NOT_CERTIFIED", "สัญญานี้ยังไม่มีการเบิกงวด โปรดใช้คำสั่งยกเลิก (Void) แทน")
	errOpenIPC   = httpx.NewError(http.StatusConflict, "IPC_OPEN", "มีใบเบิกงวดที่ยังไม่จบ โปรดอนุมัติหรือยกเลิกใบเบิกงวดนั้นก่อน")
)

// ContractLineInput อ้าง ID เดิมเมื่อแก้ไขบรรทัดที่มีอยู่ เพื่อให้ผลงานที่รับรองแล้วยังผูกกับบรรทัดเดิม
type ContractLineInput struct {
	ID          *uuid.UUID      `json:"id"`
	WBSID       uuid.UUID       `json:"wbsId"`
	Description string          `json:"description"`
	Amount      decimal.Decimal `json:"amount"`
}

type ContractInput struct {
	ProjectID     uuid.UUID           `json:"projectId"`
	VendorID      uuid.UUID           `json:"vendorId"`
	Scope         string              `json:"scope"`
	AdvancePct    decimal.Decimal     `json:"advancePct"`
	RetentionPct  decimal.Decimal     `json:"retentionPct"`
	VATPct        decimal.Decimal     `json:"vatPct"`
	WHTPct        decimal.Decimal     `json:"whtPct"`
	WarrantyUntil *string             `json:"warrantyUntil"`
	Lines         []ContractLineInput `json:"lines"`
	Reason        string              `json:"reason"`
	Version       int                 `json:"version"`
}

func (in *ContractInput) validate() error {
	f := valid.Fields{}
	f.Check(in.ProjectID != uuid.Nil, "projectId", "โปรดเลือกโครงการ")
	f.Check(in.VendorID != uuid.Nil, "vendorId", "โปรดเลือกผู้รับเหมาช่วง")
	f.Text(&in.Scope, "scope", "โปรดระบุขอบเขตงาน")
	for _, p := range []struct {
		value decimal.Decimal
		field string
	}{{in.AdvancePct, "advancePct"}, {in.RetentionPct, "retentionPct"}, {in.VATPct, "vatPct"}, {in.WHTPct, "whtPct"}} {
		f.Check(valid.Decimal(p.value, 2) && p.value.LessThanOrEqual(hundred), p.field, "ต้องอยู่ระหว่าง 0 ถึง 100 และมีทศนิยมไม่เกิน 2 ตำแหน่ง")
	}
	f.Check(in.WarrantyUntil == nil || valid.Date(*in.WarrantyUntil), "warrantyUntil", "วันที่ไม่ถูกต้อง")
	f.Check(in.RetentionPct.IsZero() || in.WarrantyUntil != nil, "warrantyUntil", "ต้องระบุวันสิ้นสุดประกันเมื่อมีการหักเงินประกันผลงาน")
	f.Check(len(in.Lines) > 0 && len(in.Lines) <= 200, "lines", "ต้องมี 1 ถึง 200 รายการ")
	seen := map[uuid.UUID]bool{}
	for i := range in.Lines {
		l, key := &in.Lines[i], fmt.Sprintf("lines.%d.", i)
		f.Check(l.WBSID != uuid.Nil, key+"wbsId", "โปรดเลือก WBS")
		f.Text(&l.Description, key+"description", "โปรดระบุรายละเอียดงาน")
		f.Check(l.Amount.Sign() > 0 && valid.Decimal(l.Amount, 2), key+"amount", "มูลค่าต้องมากกว่า 0 และมีทศนิยมไม่เกิน 2 ตำแหน่ง")
		if l.ID != nil {
			f.Check(!seen[*l.ID], key+"description", "มีรายการนี้แล้ว")
			seen[*l.ID] = true
		}
	}
	return f.Err()
}

// ---- อ่านข้อมูล

type ContractSummary struct {
	ID          uuid.UUID       `json:"id"`
	DocNo       string          `json:"docNo"`
	Revision    int             `json:"revision"`
	ProjectID   uuid.UUID       `json:"projectId"`
	ProjectCode string          `json:"projectCode"`
	ProjectName string          `json:"projectName"`
	VendorName  string          `json:"vendorName"`
	Scope       string          `json:"scope"`
	Total       decimal.Decimal `json:"total"`
	Certified   decimal.Decimal `json:"certified"`
	OverBudget  bool            `json:"overBudget"`
	Status      string          `json:"status"`
	CreatedBy   string          `json:"createdBy"`
	CreatedAt   time.Time       `json:"createdAt"`
	CreatorID   uuid.UUID       `json:"-"`
}

const contractSQL = `
	SELECT c.id, c.doc_no, c.revision, p.id, p.code, p.name, v.name, c.scope, c.total_amount,
	  (SELECT coalesce(sum(gross_amount), 0) FROM subcon.ipcs WHERE contract_id = c.id AND status = 'POSTED_TO_AP'), c.over_budget, c.status, u.display_name, c.created_at, c.created_by
	FROM subcon.contracts c JOIN project.projects p ON p.id = c.project_id JOIN procurement.vendors v ON v.id = c.vendor_id JOIN iam.users u ON u.id = c.created_by`

// canRead ผู้ที่มีแค่สิทธิ์สร้าง เช่น PM เห็นเฉพาะสัญญาที่ตนเองขอ (SRS 4.1)
func canRead(u *auth.User, creator uuid.UUID) bool {
	return u.Can("subcon_contract", "READ") || u.ID == creator
}

func (s *Service) ListContracts(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	if !u.Can("subcon_contract", "READ") && !u.Can("subcon_contract", "CREATE") {
		return httpx.ErrForbidden
	}
	var out []ContractSummary
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[ContractSummary](ctx, tx, contractSQL+` WHERE $1 OR c.created_by = $2 ORDER BY c.created_at DESC, c.id LIMIT 300`, u.Can("subcon_contract", "READ"), u.ID)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

type ContractLine struct {
	ID          uuid.UUID       `json:"id"`
	WBSID       uuid.UUID       `json:"wbsId"`
	WBSCode     string          `json:"wbsCode"`
	WBSName     string          `json:"wbsName"`
	Description string          `json:"description"`
	Amount      decimal.Decimal `json:"amount"`
	Certified   decimal.Decimal `json:"certified"`
}

type ContractRevision struct {
	Revision  int             `json:"revision"`
	Total     decimal.Decimal `json:"total"`
	Reason    string          `json:"reason"`
	CreatedBy string          `json:"createdBy"`
	CreatedAt time.Time       `json:"createdAt"`
}

// ContractBudget เทียบยอดที่ต้องใช้เพิ่มกับงบคงเหลือของแต่ละ WBS ให้ผู้อนุมัติเห็น
type ContractBudget struct {
	WBSCode   string          `json:"wbsCode"`
	WBSName   string          `json:"wbsName"`
	Remaining decimal.Decimal `json:"remaining"`
	Required  decimal.Decimal `json:"required"`
}

type Contract struct {
	ContractSummary
	VendorID      uuid.UUID           `json:"vendorId"`
	AdvancePct    decimal.Decimal     `json:"advancePct"`
	RetentionPct  decimal.Decimal     `json:"retentionPct"`
	VATPct        decimal.Decimal     `json:"vatPct"`
	WHTPct        decimal.Decimal     `json:"whtPct"`
	WarrantyUntil *string             `json:"warrantyUntil"`
	CloseReason   *string             `json:"closeReason"`
	Version       int                 `json:"version"`
	AdvanceLeft   decimal.Decimal     `json:"advanceLeft"`
	RetentionHeld decimal.Decimal     `json:"retentionHeld"`
	RetentionFree decimal.Decimal     `json:"retentionReleasable"`
	Lines         []ContractLine      `json:"lines"`
	Revisions     []ContractRevision  `json:"revisions"`
	Certificates  []IPCSummary        `json:"certificates"`
	Releases      []ReleaseSummary    `json:"releases"`
	Budget        []ContractBudget    `json:"budget"`
	Actions       []string            `json:"actions"`
	Route         *approval.RouteView `json:"route"`
}

func (s *Service) GetContract(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondContract(w, r, http.StatusOK, id)
}

func (s *Service) respondContract(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var c Contract
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		list, err := db.List[ContractSummary](ctx, tx, contractSQL+` WHERE c.id = $1`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 || !canRead(u, list[0].CreatorID) {
			return httpx.ErrNotFound
		}
		c.ContractSummary = list[0]
		if err := tx.QueryRow(ctx, `
			SELECT vendor_id, advance_pct, retention_pct, vat_pct, wht_pct, warranty_until::text, close_reason, version FROM subcon.contracts WHERE id = $1`, id).
			Scan(&c.VendorID, &c.AdvancePct, &c.RetentionPct, &c.VATPct, &c.WHTPct, &c.WarrantyUntil, &c.CloseReason, &c.Version); err != nil {
			return err
		}
		if c.Lines, err = db.List[ContractLine](ctx, tx, `
			SELECT l.id, w.id, w.code, w.name_th, l.description, l.amount, `+lineCertified+`
			FROM subcon.contract_lines l JOIN project.wbs_codes w ON w.id = l.wbs_id WHERE l.contract_id = $1 ORDER BY l.line_no`, id); err != nil {
			return err
		}
		if c.Revisions, err = db.List[ContractRevision](ctx, tx, `
			SELECT r.revision, (r.snapshot ->> 'total')::numeric, r.reason, u.display_name, r.created_at
			FROM subcon.contract_revisions r JOIN iam.users u ON u.id = r.created_by WHERE r.contract_id = $1 ORDER BY r.revision DESC`, id); err != nil {
			return err
		}
		if c.Certificates, err = db.List[IPCSummary](ctx, tx, ipcSQL+` WHERE i.contract_id = $1 ORDER BY i.period_no DESC`, id); err != nil {
			return err
		}
		if c.Releases, err = db.List[ReleaseSummary](ctx, tx, releaseSQL+` WHERE x.contract_id = $1 ORDER BY x.created_at DESC`, id); err != nil {
			return err
		}
		m, err := contractMoney(ctx, tx, id)
		if err != nil {
			return err
		}
		c.AdvanceLeft, c.RetentionHeld, c.RetentionFree = m.AdvanceLeft, m.RetentionHeld, m.RetentionFree
		c.Budget = []ContractBudget{}
		if slices.Contains([]string{"DRAFT", "PENDING_APPROVAL", "RETURNED"}, c.Status) {
			if c.Budget, err = db.List[ContractBudget](ctx, tx, `
				SELECT w.code, w.name_th, coalesce(b.control_budget - b.committed - b.uninstalled - b.actual, 0), n.need - coalesce(k.amount, 0)
				FROM (SELECT l.wbs_id, sum(l.amount - `+lineCertified+`) AS need FROM subcon.contract_lines l WHERE l.contract_id = $1 GROUP BY 1) n
				JOIN project.wbs_codes w ON w.id = n.wbs_id JOIN subcon.contracts c ON c.id = $1
				LEFT JOIN subcon.contract_commitments k ON k.contract_id = c.id AND k.wbs_id = n.wbs_id
				LEFT JOIN cost.project_budgets b ON b.project_id = c.project_id AND b.wbs_id = n.wbs_id ORDER BY w.code`, id); err != nil {
				return err
			}
		}
		c.Actions = contractActions(u, &c)
		c.Route, err = approval.LatestRoute(ctx, tx, docContract, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, status, c)
}

func contractActions(u *auth.User, c *Contract) []string {
	out := []string{}
	open := slices.ContainsFunc(c.Certificates, func(i IPCSummary) bool { return slices.Contains(openIPC, i.Status) })
	draft := c.Status == "DRAFT" || c.Status == "RETURNED"
	active := c.Status == "APPROVED" || c.Status == "PARTIALLY_CERTIFIED"
	update := u.Can("subcon_contract", "UPDATE")
	if draft && (update || u.ID == c.CreatorID) {
		out = append(out, "EDIT")
		if c.Revision == 0 {
			out = append(out, "CANCEL")
		}
	}
	if draft && update {
		out = append(out, "SUBMIT")
		if c.Revision > 0 {
			out = append(out, "WITHDRAW_AMENDMENT")
		}
	}
	if active && !open && update {
		out = append(out, "AMEND")
	}
	if u.Can("subcon_contract", "VOID") && !open {
		switch c.Status {
		case "APPROVED":
			out = append(out, "VOID")
		case "PARTIALLY_CERTIFIED":
			out = append(out, "SHORT_CLOSE")
		}
	}
	if active && !open && u.Can("subcon_ipc", "UPDATE") {
		out = append(out, "CREATE_IPC")
	}
	if u.Can("retention", "CREATE") && c.RetentionFree.Sign() > 0 && c.WarrantyUntil != nil && *c.WarrantyUntil <= db.Today() {
		out = append(out, "RELEASE_RETENTION")
	}
	return out
}

// money คือยอดสะสมของสัญญาจากงวดที่รับรองแล้ว RetentionFree หักใบคืนเงินประกันที่ยังไม่จบด้วย
type money struct {
	AdvanceLeft, RetentionHeld, RetentionFree decimal.Decimal
}

func contractMoney(ctx context.Context, tx pgx.Tx, id uuid.UUID) (m money, err error) {
	err = tx.QueryRow(ctx, `
		SELECT round(c.total_amount * c.advance_pct / 100, 2) - i.advance, i.retention - r.paid, i.retention - r.paid - r.waiting
		FROM subcon.contracts c,
		  LATERAL (SELECT coalesce(sum(advance_deduct), 0) AS advance, coalesce(sum(retention_deduct), 0) AS retention FROM subcon.ipcs WHERE contract_id = c.id AND status = 'POSTED_TO_AP') i,
		  LATERAL (SELECT coalesce(sum(amount) FILTER (WHERE status = 'APPROVED'), 0) AS paid,
		                  coalesce(sum(amount) FILTER (WHERE status IN ('DRAFT','PENDING_APPROVAL','RETURNED')), 0) AS waiting FROM subcon.retention_releases WHERE contract_id = c.id) r
		WHERE c.id = $1`, id).Scan(&m.AdvanceLeft, &m.RetentionHeld, &m.RetentionFree)
	m.AdvanceLeft = decimal.Max(m.AdvanceLeft, decimal.Zero)
	return m, err
}

type Contractor struct {
	ID   uuid.UUID `json:"id"`
	Code string    `json:"code"`
	Name string    `json:"name"`
}

// ListContractors คืนเฉพาะรหัสและชื่อ เพราะผู้ทำสัญญาไม่มีสิทธิ์อ่านทะเบียนคู่ค้าตาม SRS 4.1
func (s *Service) ListContractors(w http.ResponseWriter, r *http.Request) error {
	var out []Contractor
	err := s.db.InTx(r.Context(), auth.Current(r.Context()).Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[Contractor](r.Context(), tx, `
			SELECT id, code, name FROM procurement.vendors WHERE status IN ('ACTIVE','ON_HOLD_BANK') AND vendor_type <> 'SUPPLIER' ORDER BY code`)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// ---- เขียนข้อมูล

type contractLine struct {
	ID          uuid.UUID       `json:"id"`
	LineNo      int             `json:"lineNo"`
	WBSID       uuid.UUID       `json:"wbsId"`
	Description string          `json:"description"`
	Amount      decimal.Decimal `json:"amount"`
	Certified   decimal.Decimal `json:"-"`
}

type lockedContract struct {
	ID, ProjectID, VendorID, Creator uuid.UUID
	DocNo, Scope, Vendor, Status     string
	Total                            decimal.Decimal
	Rates                            IPCRates
	WarrantyUntil                    *string
	Revision, Version                int
	Lines                            []contractLine
	Committed                        map[uuid.UUID]decimal.Decimal // ต่อ WBS
}

// lineCertified คือมูลค่าที่รับรองแล้วของบรรทัด l
const lineCertified = `coalesce((SELECT sum(x.amount) FROM subcon.ipc_lines x JOIN subcon.ipcs i ON i.id = x.ipc_id WHERE x.contract_line_id = l.id AND i.status = 'POSTED_TO_AP'), 0)`

func lockContract(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*lockedContract, error) {
	c := &lockedContract{ID: id}
	err := tx.QueryRow(ctx, `
		SELECT c.project_id, c.vendor_id, c.created_by, c.doc_no, c.scope, v.name, c.status, c.total_amount, c.advance_pct, c.retention_pct, c.vat_pct, c.wht_pct, c.warranty_until::text, c.revision, c.version
		FROM subcon.contracts c JOIN procurement.vendors v ON v.id = c.vendor_id WHERE c.id = $1 FOR UPDATE OF c`, id).
		Scan(&c.ProjectID, &c.VendorID, &c.Creator, &c.DocNo, &c.Scope, &c.Vendor, &c.Status, &c.Total,
			&c.Rates.AdvancePct, &c.Rates.RetentionPct, &c.Rates.VATPct, &c.Rates.WHTPct, &c.WarrantyUntil, &c.Revision, &c.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	c.Lines, err = db.List[contractLine](ctx, tx, `
		SELECT l.id, l.line_no, l.wbs_id, l.description, l.amount, `+lineCertified+` FROM subcon.contract_lines l WHERE l.contract_id = $1 ORDER BY l.line_no`, id)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `SELECT wbs_id, amount FROM subcon.contract_commitments WHERE contract_id = $1`, id)
	if err != nil {
		return nil, err
	}
	c.Committed = map[uuid.UUID]decimal.Decimal{}
	var wbs uuid.UUID
	var amount decimal.Decimal
	_, err = pgx.ForEachRow(rows, []any{&wbs, &amount}, func() error { c.Committed[wbs] = amount; return nil })
	return c, err
}

func openContract(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, version int, statuses ...string) (*lockedContract, error) {
	c, err := lockContract(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if !canRead(u, c.Creator) {
		return nil, httpx.ErrNotFound
	}
	if c.Version != version || !slices.Contains(statuses, c.Status) {
		return nil, httpx.ErrConflict
	}
	return c, nil
}

func (c *lockedContract) certified() decimal.Decimal {
	sum := decimal.Zero
	for _, l := range c.Lines {
		sum = sum.Add(l.Certified)
	}
	return sum
}

// noOpenIPC กันไม่ให้เปลี่ยนมูลค่าสัญญาระหว่างที่มีงวดรออนุมัติ
func noOpenIPC(ctx context.Context, tx pgx.Tx, contract uuid.UUID) error {
	var open bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM subcon.ipcs WHERE contract_id = $1 AND status = ANY ($2))`, contract, openIPC).Scan(&open); err != nil {
		return err
	}
	if open {
		return errOpenIPC
	}
	return nil
}

func (s *Service) CreateContract(w http.ResponseWriter, r *http.Request) error {
	var in ContractInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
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
			docNo, err := db.NextDocNo(ctx, tx, "SC")
			if err != nil {
				return id, err
			}
			// ยอดจริงคำนวณใน saveContract
			if err := tx.QueryRow(ctx, `
				INSERT INTO subcon.contracts (doc_no, project_id, vendor_id, scope, total_amount, created_by) VALUES ($1, $2, $3, $4, 1, $5) RETURNING id`,
				docNo, in.ProjectID, in.VendorID, in.Scope, u.ID).Scan(&id); err != nil {
				if db.Violates(err, "contracts_vendor_id_fkey") {
					return id, httpx.Invalid(map[string]string{"vendorId": "ไม่พบคู่ค้านี้"})
				}
				return id, err
			}
			if err := saveContract(ctx, tx, u, &lockedContract{ID: id, ProjectID: in.ProjectID}, in); err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docContract, id.String(), map[string]any{"doc_no": docNo, "vendor_id": in.VendorID})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondContract(w, r, http.StatusCreated, id)
}

// saveContract บันทึกหัวสัญญาและบรรทัด บรรทัดที่เคยรับรองงวดแล้วลบหรือย้าย WBS ไม่ได้ และลดต่ำกว่าที่รับรองแล้วไม่ได้
func saveContract(ctx context.Context, tx pgx.Tx, u *auth.User, c *lockedContract, in ContractInput) error {
	f := valid.Fields{}
	f.Check(in.ProjectID == c.ProjectID, "projectId", "เปลี่ยนโครงการของสัญญาไม่ได้")
	f.Check(c.certified().IsZero() || in.VendorID == c.VendorID, "vendorId", "มีการเบิกงวดแล้ว จึงเปลี่ยนผู้รับเหมาช่วงไม่ได้")
	var usable, changedBank bool
	err := tx.QueryRow(ctx, `
		SELECT status IN ('ACTIVE','ON_HOLD_BANK') AND vendor_type <> 'SUPPLIER',
		  EXISTS (SELECT 1 FROM procurement.vendor_bank_accounts b WHERE b.vendor_id = v.id AND b.changed_by = $2)
		FROM procurement.vendors v WHERE id = $1`, in.VendorID, u.ID).Scan(&usable, &changedBank)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if changedBank {
		return errSoD03
	}
	f.Check(usable, "vendorId", "คู่ค้านี้ยังไม่เปิดใช้งาน หรือไม่ใช่ผู้รับเหมาช่วง")

	total, keep := decimal.Zero, []uuid.UUID{}
	for i, l := range in.Lines {
		key := fmt.Sprintf("lines.%d.", i)
		var budgeted bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cost.project_budgets WHERE project_id = $1 AND wbs_id = $2)`, c.ProjectID, l.WBSID).Scan(&budgeted); err != nil {
			return err
		}
		f.Check(budgeted, key+"wbsId", "WBS นี้ยังไม่มี Control Budget ในโครงการ")
		total = total.Add(l.Amount)
		if l.ID == nil {
			continue
		}
		at := slices.IndexFunc(c.Lines, func(x contractLine) bool { return x.ID == *l.ID })
		if at < 0 {
			f.Check(false, key+"description", "ไม่พบรายการนี้ในสัญญา")
			continue
		}
		old := c.Lines[at]
		keep = append(keep, old.ID)
		f.Check(l.Amount.GreaterThanOrEqual(old.Certified), key+"amount", "รับรองงวดไปแล้ว "+old.Certified.StringFixed(2)+" บาท จึงลดต่ำกว่านี้ไม่ได้")
		f.Check(old.Certified.IsZero() || l.WBSID == old.WBSID, key+"wbsId", "เปลี่ยน WBS ของรายการที่รับรองงวดแล้วไม่ได้")
	}
	f.Check(valid.Decimal(total, 2), "lines", "ยอดรวมสูงเกินไป")
	if err := f.Err(); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE subcon.contracts SET vendor_id = $2, scope = $3, total_amount = $4, advance_pct = $5, retention_pct = $6, vat_pct = $7, wht_pct = $8, warranty_until = $9, version = version + 1 WHERE id = $1`,
		c.ID, in.VendorID, in.Scope, total, in.AdvancePct, in.RetentionPct, in.VATPct, in.WHTPct, in.WarrantyUntil); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM subcon.contract_lines WHERE contract_id = $1 AND id <> ALL ($2)`, c.ID, keep); err != nil {
		if db.Violates(err, "ipc_lines_contract_line_id_fkey") {
			return httpx.Invalid(map[string]string{"lines": "ลบรายการที่เคยอยู่ในใบเบิกงวดไม่ได้"})
		}
		return err
	}
	for i, l := range in.Lines {
		if l.ID != nil {
			_, err = tx.Exec(ctx, `UPDATE subcon.contract_lines SET line_no = $2, wbs_id = $3, description = $4, amount = $5 WHERE id = $1`, l.ID, i+1, l.WBSID, l.Description, l.Amount)
		} else {
			_, err = tx.Exec(ctx, `INSERT INTO subcon.contract_lines (contract_id, line_no, wbs_id, description, amount) VALUES ($1, $2, $3, $4, $5)`, c.ID, i+1, l.WBSID, l.Description, l.Amount)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) changeContract(w http.ResponseWriter, r *http.Request, change func(context.Context, pgx.Tx, *auth.User, uuid.UUID, ContractInput) error) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in ContractInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error { return change(ctx, tx, u, id, in) }); err != nil {
		return err
	}
	return s.respondContract(w, r, http.StatusOK, id)
}

func (s *Service) UpdateContract(w http.ResponseWriter, r *http.Request) error {
	return s.changeContract(w, r, func(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, in ContractInput) error {
		c, err := openContract(ctx, tx, u, id, in.Version, "DRAFT", "RETURNED")
		if err != nil {
			return err
		}
		if !u.Can("subcon_contract", "UPDATE") && u.ID != c.Creator {
			return httpx.ErrForbidden
		}
		if err := saveContract(ctx, tx, u, c, in); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docContract, id.String(), map[string]any{"doc_no": c.DocNo})
	})
}

func (s *Service) SubmitContract(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		c, err := openContract(ctx, tx, u, id, version, "DRAFT", "RETURNED")
		if err != nil {
			return err
		}
		return s.submitContract(ctx, tx, u, c)
	})
	if err != nil {
		return err
	}
	return s.respondContract(w, r, http.StatusOK, id)
}

func (s *Service) submitContract(ctx context.Context, tx pgx.Tx, u *auth.User, c *lockedContract) error {
	over, err := c.overBudget(ctx, tx)
	if err != nil {
		return err
	}
	variant, tags := "IN_BUDGET", []string{}
	if over {
		variant, tags = "OVER_BUDGET", append(tags, "OVER_BUDGET")
	}
	if c.Revision > 0 {
		tags = append(tags, "AMENDED")
	}
	if _, err := tx.Exec(ctx, `UPDATE subcon.contracts SET status = 'PENDING_APPROVAL', over_budget = $2, version = version + 1 WHERE id = $1`, c.ID, over); err != nil {
		return err
	}
	return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docContract, DocID: c.ID, DocNo: c.DocNo, Title: "จ้าง " + c.Vendor + " " + c.Scope, Variant: variant,
		ProjectID: &c.ProjectID, Amount: c.Total, RoutedAmount: c.Total, Tags: tags, CreatedBy: u.ID})
}

// outstanding คือมูลค่างานที่ยังไม่รับรองของแต่ละ WBS
func (c *lockedContract) outstanding() map[uuid.UUID]decimal.Decimal {
	out := map[uuid.UUID]decimal.Decimal{}
	for _, l := range c.Lines {
		out[l.WBSID] = out[l.WBSID].Add(l.Amount.Sub(l.Certified))
	}
	return out
}

// wbs คืน WBS ที่สัญญาแตะทั้งหมดเรียงลำดับ เพื่อล็อกแถวงบตามลำดับเดียวกันเสมอ
func (c *lockedContract) wbs() []uuid.UUID {
	list := []uuid.UUID{}
	for _, l := range c.Lines {
		list = append(list, l.WBSID)
	}
	for id := range c.Committed {
		list = append(list, id)
	}
	slices.SortFunc(list, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	return slices.Compact(list)
}

func (c *lockedContract) overBudget(ctx context.Context, tx pgx.Tx) (over bool, err error) {
	need := c.outstanding()
	for _, wbs := range c.wbs() {
		b, err := cost.Lock(ctx, tx, c.ProjectID, wbs)
		if err != nil {
			return over, err
		}
		if extra := need[wbs].Sub(c.Committed[wbs]); extra.Sign() > 0 && extra.GreaterThan(b.Remaining()) {
			over = true
		}
	}
	return over, nil
}

// commit ปรับยอด Committed ของแต่ละ WBS ให้เท่ากับ target
func (c *lockedContract) commit(ctx context.Context, tx pgx.Tx, event string, target map[uuid.UUID]decimal.Decimal, actor uuid.UUID) error {
	today := db.Today()
	for _, wbs := range c.wbs() {
		if _, err := cost.Post(ctx, tx, cost.Entry{ProjectID: c.ProjectID, WBSID: wbs, Event: event, SourceType: docContract, SourceID: c.ID,
			Committed: target[wbs].Sub(c.Committed[wbs]), DocumentDate: today, PostingDate: today, By: actor}); err != nil {
			return err
		}
		if err := c.setCommitted(ctx, tx, wbs, target[wbs]); err != nil {
			return err
		}
	}
	return nil
}

func (c *lockedContract) setCommitted(ctx context.Context, tx pgx.Tx, wbs uuid.UUID, amount decimal.Decimal) error {
	c.Committed[wbs] = amount
	_, err := tx.Exec(ctx, `
		INSERT INTO subcon.contract_commitments (contract_id, wbs_id, amount) VALUES ($1, $2, $3) ON CONFLICT (contract_id, wbs_id) DO UPDATE SET amount = excluded.amount`, c.ID, wbs, amount)
	return err
}

type contractSnapshot struct {
	VendorID      uuid.UUID       `json:"vendorId"`
	Scope         string          `json:"scope"`
	Total         decimal.Decimal `json:"total"`
	Rates         IPCRates        `json:"rates"`
	WarrantyUntil *string         `json:"warrantyUntil"`
	OverBudget    bool            `json:"overBudget"`
	Status        string          `json:"status"`
	Lines         []contractLine  `json:"lines"`
}

// AmendContract เก็บฉบับที่อนุมัติแล้ว บันทึกเงื่อนไขใหม่ และเริ่มรอบอนุมัติใหม่ทั้งหมด ถ้าไม่อนุมัติ สัญญากลับไปใช้ฉบับเดิม
func (s *Service) AmendContract(w http.ResponseWriter, r *http.Request) error {
	return s.changeContract(w, r, func(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, in ContractInput) error {
		f := valid.Fields{}
		f.Text(&in.Reason, "reason", "โปรดระบุเหตุผลที่แก้ไข")
		if err := f.Err(); err != nil {
			return err
		}
		c, err := openContract(ctx, tx, u, id, in.Version, "APPROVED", "PARTIALLY_CERTIFIED")
		if err != nil {
			return err
		}
		if err := noOpenIPC(ctx, tx, id); err != nil {
			return err
		}
		snap := contractSnapshot{VendorID: c.VendorID, Scope: c.Scope, Total: c.Total, Rates: c.Rates, WarrantyUntil: c.WarrantyUntil, Status: c.Status, Lines: c.Lines}
		if err := tx.QueryRow(ctx, `SELECT over_budget FROM subcon.contracts WHERE id = $1`, id).Scan(&snap.OverBudget); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO subcon.contract_revisions (contract_id, revision, snapshot, reason, created_by) VALUES ($1, $2, $3, $4, $5)`, id, c.Revision, snap, in.Reason, u.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE subcon.contracts SET revision = revision + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		if err := saveContract(ctx, tx, u, c, in); err != nil {
			return err
		}
		if err := audit.Write(ctx, tx, u.ID, "AMEND", docContract, id.String(), map[string]any{"doc_no": c.DocNo, "reason": in.Reason, "from_total": c.Total}); err != nil {
			return err
		}
		if c, err = lockContract(ctx, tx, id); err != nil {
			return err
		}
		return s.submitContract(ctx, tx, u, c)
	})
}

func (c *lockedContract) restore(ctx context.Context, tx pgx.Tx) error {
	var raw []byte
	if err := tx.QueryRow(ctx, `SELECT snapshot FROM subcon.contract_revisions WHERE contract_id = $1 AND revision = $2`, c.ID, c.Revision-1).Scan(&raw); err != nil {
		return err
	}
	var snap contractSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE subcon.contracts SET vendor_id = $2, scope = $3, total_amount = $4, advance_pct = $5, retention_pct = $6, vat_pct = $7, wht_pct = $8, warranty_until = $9, over_budget = $10, status = $11,
		  version = version + 1 WHERE id = $1`,
		c.ID, snap.VendorID, snap.Scope, snap.Total, snap.Rates.AdvancePct, snap.Rates.RetentionPct, snap.Rates.VATPct, snap.Rates.WHTPct, snap.WarrantyUntil, snap.OverBudget, snap.Status); err != nil {
		return err
	}
	keep := []uuid.UUID{}
	for _, l := range snap.Lines {
		keep = append(keep, l.ID)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM subcon.contract_lines WHERE contract_id = $1 AND id <> ALL ($2)`, c.ID, keep); err != nil {
		return err
	}
	for _, l := range snap.Lines {
		if _, err := tx.Exec(ctx, `
			INSERT INTO subcon.contract_lines (id, contract_id, line_no, wbs_id, description, amount) VALUES ($1, $2, $3, $4, $5, $6)
			ON CONFLICT (id) DO UPDATE SET line_no = excluded.line_no, wbs_id = excluded.wbs_id, description = excluded.description, amount = excluded.amount`,
			l.ID, c.ID, l.LineNo, l.WBSID, l.Description, l.Amount); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) onContractDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, actor uuid.UUID) error {
	c, err := lockContract(ctx, tx, id)
	if err != nil {
		return err
	}
	if outcome == approval.Rejected && c.Revision > 0 {
		return c.restore(ctx, tx)
	}
	if outcome != approval.Approved {
		return c.setStatus(ctx, tx, outcome)
	}
	// งบอาจถูกใช้ไประหว่างรออนุมัติ ถ้าเส้นทางที่อนุมัติไม่ใช่เส้นทางเกินงบ ต้องส่งอนุมัติใหม่
	over, err := c.overBudget(ctx, tx)
	if err != nil {
		return err
	}
	var approvedOver bool
	if err := tx.QueryRow(ctx, `SELECT over_budget FROM subcon.contracts WHERE id = $1`, id).Scan(&approvedOver); err != nil {
		return err
	}
	if over && !approvedOver {
		return httpx.NewError(http.StatusUnprocessableEntity, "OVER_BUDGET", "งบคงเหลือไม่พอแล้ว โปรดส่งกลับให้ผู้จัดทำส่งอนุมัติใหม่แบบเกินงบ")
	}
	if err := c.commit(ctx, tx, fmt.Sprintf("COMMIT:%d", c.Revision), c.outstanding(), actor); err != nil {
		return err
	}
	return c.setStatus(ctx, tx, c.progress())
}

// progress คือสถานะของสัญญาที่อนุมัติแล้วตามผลงานที่รับรอง
func (c *lockedContract) progress() string {
	switch done := c.certified(); {
	case done.IsZero():
		return "APPROVED"
	case done.LessThan(c.Total):
		return "PARTIALLY_CERTIFIED"
	}
	return "CLOSED"
}

func (c *lockedContract) setStatus(ctx context.Context, tx pgx.Tx, status string) error {
	_, err := tx.Exec(ctx, `UPDATE subcon.contracts SET status = $2, version = version + 1 WHERE id = $1`, c.ID, status)
	return err
}

type closeInput struct {
	Version int    `json:"version"`
	Reason  string `json:"reason"`
}

func readClose(w http.ResponseWriter, r *http.Request, needsReason bool) (id uuid.UUID, in closeInput, err error) {
	if id, err = httpx.PathID(r, "id"); err != nil {
		return id, in, err
	}
	if err = httpx.Decode(w, r, &in); err != nil || !needsReason {
		return id, in, err
	}
	f := valid.Fields{}
	f.Text(&in.Reason, "reason", "โปรดระบุเหตุผล")
	return id, in, f.Err()
}

// CancelContract ยกเลิกฉบับร่าง หรือถอนการแก้ไขที่ถูกส่งกลับแล้วกลับไปใช้ฉบับที่อนุมัติล่าสุด
func (s *Service) CancelContract(w http.ResponseWriter, r *http.Request) error {
	id, in, err := readClose(w, r, false)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		c, err := openContract(ctx, tx, u, id, in.Version, "DRAFT", "RETURNED")
		if err != nil {
			return err
		}
		if !u.Can("subcon_contract", "UPDATE") && (u.ID != c.Creator || c.Revision > 0) {
			return httpx.ErrForbidden
		}
		action := "CANCEL"
		if c.Revision > 0 {
			action, err = "WITHDRAW_AMENDMENT", c.restore(ctx, tx)
		} else {
			err = c.setStatus(ctx, tx, "CANCELLED")
		}
		if err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, action, docContract, id.String(), map[string]any{"doc_no": c.DocNo})
	})
	if err != nil {
		return err
	}
	return s.respondContract(w, r, http.StatusOK, id)
}

func (s *Service) VoidContract(w http.ResponseWriter, r *http.Request) error {
	return s.endContract(w, r, "VOIDED")
}

// ShortCloseContract ปิดยอดงานที่ยังไม่ได้เบิกและคืน Committed เงินประกันที่หักไว้ยังคืนได้ตามปกติ
func (s *Service) ShortCloseContract(w http.ResponseWriter, r *http.Request) error {
	return s.endContract(w, r, "SHORT_CLOSED")
}

func (s *Service) endContract(w http.ResponseWriter, r *http.Request, status string) error {
	id, in, err := readClose(w, r, true)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		c, err := openContract(ctx, tx, u, id, in.Version, "APPROVED", "PARTIALLY_CERTIFIED")
		if err != nil {
			return err
		}
		if status == "VOIDED" && c.Status != "APPROVED" {
			return errCertified
		}
		if status == "SHORT_CLOSED" && c.Status != "PARTIALLY_CERTIFIED" {
			return errUnbilled
		}
		if err := noOpenIPC(ctx, tx, id); err != nil {
			return err
		}
		if err := c.commit(ctx, tx, status, nil, u.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE subcon.contracts SET status = $2, close_reason = $3, version = version + 1 WHERE id = $1`, id, status, in.Reason); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, status, docContract, id.String(), map[string]any{"doc_no": c.DocNo, "reason": in.Reason})
	})
	if err != nil {
		return err
	}
	return s.respondContract(w, r, http.StatusOK, id)
}
