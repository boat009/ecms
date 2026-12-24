package accounting

import (
	"context"
	"errors"
	"net/http"
	"slices"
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
	"ecms/backend/internal/platform/notify"
	"ecms/backend/internal/platform/valid"
)

const (
	kindAdvance   = "ADVANCE"
	kindProgress  = "PROGRESS"
	kindRetention = "RETENTION"

	// สถานะของบิลที่อนุมัติแล้ว ยอดเข้าลูกหนี้และรับเงินได้
	billedStatuses = `('APPROVED','ETAX_ISSUED','ETAX_FAILED','PARTIALLY_PAID','PAID')`
)

var hundred = decimal.NewFromInt(100)

// ---- ฐานะการวางบิลของสัญญา

// billingPosition คือยอดสะสมของบิลที่ส่งอนุมัติแล้ว รวมยอดยกมา
type billingPosition struct {
	Value, AdvancePct, RetentionPct decimal.Decimal
	Progress                        decimal.Decimal // มูลค่างานที่วางบิลแล้ว
	AdvanceBilled                   decimal.Decimal
	AdvanceLeft                     decimal.Decimal // เงินล่วงหน้าที่ยังหักคืนไม่หมด
	RetentionHeld                   decimal.Decimal
}

// ยอดยกมาไม่ได้แยกเงินล่วงหน้าที่หักคืนแล้ว จึงถือว่าหักตามอัตราในสัญญาจากงานที่วางบิลไปแล้ว
const positionSQL = `
	SELECT c.original_value + c.approved_vo_value, c.advance_pct, c.retention_pct,
	  x.progress + o.billed, x.advance + o.advance + round(o.billed * c.advance_pct / 100, 2), x.advance - x.deducted + o.advance, x.held - x.released + o.retention
	FROM project.client_contracts c
	CROSS JOIN LATERAL (
	  SELECT coalesce(sum(gross_amount) FILTER (WHERE kind = 'PROGRESS'), 0) AS progress, coalesce(sum(gross_amount) FILTER (WHERE kind = 'ADVANCE'), 0) AS advance,
	    coalesce(sum(advance_deduct), 0) AS deducted, coalesce(sum(retention_deduct), 0) AS held, coalesce(sum(gross_amount) FILTER (WHERE kind = 'RETENTION'), 0) AS released
	  FROM finance.ar_billings b WHERE b.contract_id = c.id AND b.id <> $2 AND b.status NOT IN ('DRAFT','RETURNED','REJECTED','CANCELLED')) x
	CROSS JOIN LATERAL (
	  SELECT coalesce(sum(cumulative_billing), 0) AS billed, coalesce(sum(advance_balance), 0) AS advance, coalesce(sum(retention_held), 0) AS retention
	  FROM finance.opening_balances o WHERE o.project_id = c.project_id AND o.status = 'LOCKED') o
	WHERE c.id = $1`

func contractPosition(ctx context.Context, tx pgx.Tx, contract, except uuid.UUID) (p billingPosition, err error) {
	err = tx.QueryRow(ctx, positionSQL, contract, except).Scan(&p.Value, &p.AdvancePct, &p.RetentionPct, &p.Progress, &p.AdvanceBilled, &p.AdvanceLeft, &p.RetentionHeld)
	return p, err
}

type billAmounts struct{ Advance, Retention, VAT decimal.Decimal }

func percent(amount, pct decimal.Decimal) decimal.Decimal {
	return amount.Mul(pct).Div(hundred).Round(2)
}

// amounts คำนวณยอดหักและ VAT จากมูลค่าก่อนหัก
// งวดงานหักคืนเงินล่วงหน้าและเงินประกันตามอัตราในสัญญา งวดที่ครบมูลค่าสัญญาหักเงินล่วงหน้าที่เหลือทั้งหมด
// ฐาน VAT ของงวดงานรวมเงินประกันไว้แล้ว ใบเรียกคืนเงินประกันจึงไม่มี VAT อีก
func (p billingPosition) amounts(kind string, gross, vatRate decimal.Decimal) (a billAmounts) {
	switch kind {
	case kindAdvance:
		a.VAT = percent(gross, vatRate)
	case kindProgress:
		a.Advance = decimal.Max(decimal.Min(percent(gross, p.AdvancePct), p.AdvanceLeft), decimal.Zero)
		if p.Progress.Add(gross).GreaterThanOrEqual(p.Value) {
			a.Advance = decimal.Max(decimal.Min(p.AdvanceLeft, gross), decimal.Zero)
		}
		a.Retention = decimal.Min(percent(gross, p.RetentionPct), gross.Sub(a.Advance))
		a.VAT = percent(gross.Sub(a.Advance), vatRate)
	}
	return a
}

// check ปฏิเสธบิลที่เกินสิทธิ์ตามสัญญา (FR-5.4, TC-AR-022)
func (p billingPosition) check(kind string, gross decimal.Decimal) error {
	over := func(limit decimal.Decimal, message string) error {
		if gross.LessThanOrEqual(limit) {
			return nil
		}
		return httpx.NewError(http.StatusUnprocessableEntity, "OVER_CONTRACT", message+" วางได้อีก "+decimal.Max(limit, decimal.Zero).StringFixed(2)+" บาท")
	}
	switch kind {
	case kindAdvance:
		return over(percent(p.Value, p.AdvancePct).Sub(p.AdvanceBilled), "เกินเงินล่วงหน้าตามสัญญา")
	case kindRetention:
		return over(p.RetentionHeld, "เกินเงินประกันผลงานที่ลูกค้าหักไว้")
	}
	return over(p.Value.Sub(p.Progress), "เกินมูลค่าสัญญารวม VO ที่อนุมัติแล้ว")
}

type BillableMilestone struct {
	ID          uuid.UUID       `json:"id"`
	Seq         int             `json:"seq"`
	Description string          `json:"description"`
	Pct         decimal.Decimal `json:"pct"`
	Amount      decimal.Decimal `json:"amount"`
	Billed      decimal.Decimal `json:"billed"`
	DueDate     *string         `json:"dueDate"`
}

type BillableContract struct {
	ID            uuid.UUID           `json:"id"`
	ContractNo    string              `json:"contractNo"`
	ProjectID     uuid.UUID           `json:"projectId"`
	ProjectCode   string              `json:"projectCode"`
	ProjectName   string              `json:"projectName"`
	ClientName    string              `json:"clientName"`
	Value         decimal.Decimal     `json:"value"`
	AdvancePct    decimal.Decimal     `json:"advancePct"`
	RetentionPct  decimal.Decimal     `json:"retentionPct"`
	Progress      decimal.Decimal     `json:"progress"`
	AdvanceBilled decimal.Decimal     `json:"advanceBilled"`
	AdvanceLeft   decimal.Decimal     `json:"advanceLeft"`
	RetentionHeld decimal.Decimal     `json:"retentionHeld"`
	Milestones    []BillableMilestone `json:"milestones"`
}

func (s *Service) ListBillable(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	var out []BillableContract
	err := s.db.InTx(ctx, auth.Current(ctx).Scope, func(tx pgx.Tx) error {
		type row struct {
			ID, Project              uuid.UUID
			No, Code, Name, Customer string
		}
		found, err := db.List[row](ctx, tx, `
			SELECT c.id, p.id, c.contract_no, p.code, p.name, p.client_name FROM project.client_contracts c JOIN project.projects p ON p.id = c.project_id
			WHERE c.status = 'APPROVED_LOCKED' ORDER BY p.code`)
		if err != nil {
			return err
		}
		out = make([]BillableContract, len(found))
		for i, c := range found {
			p, err := contractPosition(ctx, tx, c.ID, uuid.Nil)
			if err != nil {
				return err
			}
			out[i] = BillableContract{ID: c.ID, ContractNo: c.No, ProjectID: c.Project, ProjectCode: c.Code, ProjectName: c.Name, ClientName: c.Customer,
				Value: p.Value, AdvancePct: p.AdvancePct, RetentionPct: p.RetentionPct, Progress: p.Progress, AdvanceBilled: p.AdvanceBilled, AdvanceLeft: p.AdvanceLeft, RetentionHeld: p.RetentionHeld}
			if out[i].Milestones, err = db.List[BillableMilestone](ctx, tx, `
				SELECT m.id, m.seq, m.description, m.pct, round(c.original_value * m.pct / 100, 2),
				  coalesce((SELECT sum(gross_amount) FROM finance.ar_billings b WHERE b.milestone_id = m.id AND b.status NOT IN ('REJECTED','CANCELLED')), 0), m.due_date::text
				FROM project.payment_milestones m JOIN project.client_contracts c ON c.id = m.contract_id WHERE m.contract_id = $1 ORDER BY m.seq`, c.ID); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// ---- ใบวางบิล

type BillingSummary struct {
	ID              uuid.UUID       `json:"id"`
	DocNo           string          `json:"docNo"`
	Kind            string          `json:"kind"`
	ProjectID       uuid.UUID       `json:"projectId"`
	ProjectCode     string          `json:"projectCode"`
	ProjectName     string          `json:"projectName"`
	ClientName      string          `json:"clientName"`
	Description     string          `json:"description"`
	Gross           decimal.Decimal `json:"gross"`
	AdvanceDeduct   decimal.Decimal `json:"advanceDeduct"`
	RetentionDeduct decimal.Decimal `json:"retentionDeduct"`
	VAT             decimal.Decimal `json:"vat"`
	Receivable      decimal.Decimal `json:"receivable"`
	Received        decimal.Decimal `json:"received"`
	Outstanding     decimal.Decimal `json:"outstanding"`
	DocumentDate    string          `json:"documentDate"`
	DueDate         string          `json:"dueDate"`
	Status          string          `json:"status"`
	CreatedBy       string          `json:"createdBy"`
	CreatedAt       time.Time       `json:"createdAt"`
	CreatorID       uuid.UUID       `json:"-"`
	Version         int             `json:"version"`
}

const billingSQL = `
	SELECT b.id, b.doc_no, b.kind, p.id, p.code, p.name, p.client_name, b.description, b.gross_amount, b.advance_deduct, b.retention_deduct, b.vat_amount, x.total, x.received, x.total - x.received,
	  b.document_date::text, b.due_date::text, b.status, u.display_name, b.created_at, b.created_by, b.version
	FROM finance.ar_billings b JOIN project.projects p ON p.id = b.project_id JOIN iam.users u ON u.id = b.created_by
	CROSS JOIN LATERAL (SELECT b.gross_amount - b.advance_deduct - b.retention_deduct + b.vat_amount AS total,
	  coalesce((SELECT sum(r.amount + r.wht_amount) FROM finance.ar_receipts r WHERE r.billing_id = b.id AND r.voided_at IS NULL), 0) AS received) x`

func (s *Service) ListBillings(w http.ResponseWriter, r *http.Request) error {
	return list[BillingSummary](s, w, r, billingSQL+` ORDER BY b.created_at DESC, b.id LIMIT 1000`)
}

type BillingReceipt struct {
	ID          uuid.UUID       `json:"id"`
	ReceivedOn  string          `json:"receivedOn"`
	PostingDate string          `json:"postingDate"`
	Amount      decimal.Decimal `json:"amount"`
	WHT         decimal.Decimal `json:"wht"`
	Reference   string          `json:"reference"`
	CreatedBy   string          `json:"createdBy"`
	VoidReason  *string         `json:"voidReason"`
	VoidedBy    *string         `json:"voidedBy"`
}

type Billing struct {
	BillingSummary
	ContractID      uuid.UUID           `json:"contractId"`
	ContractNo      string              `json:"contractNo"`
	MilestoneID     *uuid.UUID          `json:"milestoneId"`
	MilestoneName   *string             `json:"milestoneName"`
	VATRate         decimal.Decimal     `json:"vatRate"`
	ClientReference string              `json:"clientReference"`
	PostingDate     *string             `json:"postingDate"`
	Receipts        []BillingReceipt    `json:"receipts"`
	CanEdit         bool                `json:"canEdit"`
	CanReceive      bool                `json:"canReceive"`
	ClientTaxID     *string             `json:"clientTaxId"`
	ETax            *ETax               `json:"etax"`
	CanSendETax     bool                `json:"canSendEtax"`
	Route           *approval.RouteView `json:"route"`
}

func (s *Service) respondBilling(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var d Billing
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		found, err := db.List[BillingSummary](ctx, tx, billingSQL+` WHERE b.id = $1`, id)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return httpx.ErrNotFound
		}
		d.BillingSummary = found[0]
		var received bool
		if err := tx.QueryRow(ctx, `
			SELECT c.id, c.contract_no, m.id, m.description, b.vat_rate, b.client_reference, b.posting_date::text, b.status IN `+billedStatuses+`, c.client_tax_id
			FROM finance.ar_billings b JOIN project.client_contracts c ON c.id = b.contract_id LEFT JOIN project.payment_milestones m ON m.id = b.milestone_id WHERE b.id = $1`, id).
			Scan(&d.ContractID, &d.ContractNo, &d.MilestoneID, &d.MilestoneName, &d.VATRate, &d.ClientReference, &d.PostingDate, &received, &d.ClientTaxID); err != nil {
			return err
		}
		if d.Receipts, err = db.List[BillingReceipt](ctx, tx, `
			SELECT r.id, r.received_on::text, r.posting_date::text, r.amount, r.wht_amount, r.reference, u.display_name, r.void_reason, v.display_name
			FROM finance.ar_receipts r JOIN iam.users u ON u.id = r.created_by LEFT JOIN iam.users v ON v.id = r.voided_by WHERE r.billing_id = $1 ORDER BY r.created_at`, id); err != nil {
			return err
		}
		d.CanEdit = d.CreatorID == u.ID && draftStatus(d.Status)
		d.CanReceive = received && u.Can("ar_billing", "UPDATE")
		if d.ETax, err = latestETax(ctx, tx, id); err != nil {
			return err
		}
		d.CanSendETax = d.CanReceive && s.etax.Configured() && d.VAT.Sign() > 0 && (d.ETax == nil || d.ETax.Status == etaxFailed)
		d.Route, err = approval.LatestRoute(ctx, tx, docBilling, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, status, d)
}

func (s *Service) GetBilling(w http.ResponseWriter, r *http.Request) error {
	return get(s.respondBilling)(w, r)
}

type BillingInput struct {
	ContractID      uuid.UUID       `json:"contractId"`
	Kind            string          `json:"kind"`
	MilestoneID     *uuid.UUID      `json:"milestoneId"`
	Description     string          `json:"description"`
	Gross           decimal.Decimal `json:"gross"`
	VATRate         decimal.Decimal `json:"vatRate"`
	ClientReference string          `json:"clientReference"`
	DocumentDate    string          `json:"documentDate"`
	DueDate         string          `json:"dueDate"`
	Version         int             `json:"version"`
}

func readBilling(w http.ResponseWriter, r *http.Request) (in BillingInput, err error) {
	if err = httpx.Decode(w, r, &in); err != nil {
		return in, err
	}
	f := valid.Fields{}
	f.Check(slices.Contains([]string{kindAdvance, kindProgress, kindRetention}, in.Kind), "kind", "โปรดเลือกประเภทบิล")
	f.Check(in.MilestoneID == nil || in.Kind == kindProgress, "milestoneId", "เลือกงวดได้เฉพาะบิลงวดงาน")
	f.Text(&in.Description, "description", "โปรดระบุรายละเอียดงานที่วางบิล")
	f.Check(in.Gross.Sign() > 0 && valid.Decimal(in.Gross, 2), "gross", messageMoney)
	f.Check(valid.Decimal(in.VATRate, 2) && in.VATRate.LessThanOrEqual(hundred), "vatRate", "ต้องอยู่ระหว่าง 0 ถึง 100")
	checkNote(f, &in.ClientReference, "clientReference")
	f.Check(valid.Date(in.DocumentDate) && in.DocumentDate <= db.Today(), "documentDate", messageNotFuture)
	f.Check(valid.Date(in.DueDate) && in.DueDate >= in.DocumentDate, "dueDate", "วันครบกำหนดต้องไม่ก่อนวันที่วางบิล")
	return in, f.Err()
}

// billableContract ล็อกสัญญาเพื่อให้บิลของสัญญาเดียวกันคำนวณยอดสะสมทีละใบ
func billableContract(ctx context.Context, tx pgx.Tx, in BillingInput) (project uuid.UUID, err error) {
	err = tx.QueryRow(ctx, `SELECT project_id FROM project.client_contracts WHERE id = $1 AND status = 'APPROVED_LOCKED' FOR UPDATE`, in.ContractID).Scan(&project)
	if errors.Is(err, pgx.ErrNoRows) {
		return project, httpx.Invalid(map[string]string{"contractId": "โปรดเลือกสัญญาที่อนุมัติแล้ว"})
	}
	if err != nil || in.MilestoneID == nil {
		return project, err
	}
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM project.payment_milestones WHERE id = $1 AND contract_id = $2)`, in.MilestoneID, in.ContractID).Scan(&ok); err != nil {
		return project, err
	}
	if !ok {
		return project, httpx.Invalid(map[string]string{"milestoneId": "งวดนี้ไม่อยู่ในสัญญา"})
	}
	return project, nil
}

func (s *Service) CreateBilling(w http.ResponseWriter, r *http.Request) error {
	in, err := readBilling(w, r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	return s.create(w, r, in, s.respondBilling, func(tx pgx.Tx, u *auth.User) (id uuid.UUID, err error) {
		project, err := billableContract(ctx, tx, in)
		if err != nil {
			return id, err
		}
		p, err := contractPosition(ctx, tx, in.ContractID, uuid.Nil)
		if err != nil {
			return id, err
		}
		a := p.amounts(in.Kind, in.Gross, in.VATRate)
		docNo, err := db.NextDocNo(ctx, tx, "BL")
		if err != nil {
			return id, err
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO finance.ar_billings (doc_no, project_id, contract_id, milestone_id, kind, description, gross_amount, advance_deduct, retention_deduct, vat_rate, vat_amount, client_reference, document_date, due_date, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15) RETURNING id`,
			docNo, project, in.ContractID, in.MilestoneID, in.Kind, in.Description, in.Gross, a.Advance, a.Retention, in.VATRate, a.VAT, in.ClientReference, in.DocumentDate, in.DueDate, u.ID).Scan(&id); err != nil {
			return id, err
		}
		return id, audit.Write(ctx, tx, u.ID, "CREATE", docBilling, id.String(), map[string]any{"doc_no": docNo, "kind": in.Kind, "gross": in.Gross})
	})
}

type lockedBilling struct {
	header
	DocNo           string
	Project         uuid.UUID
	Contract        uuid.UUID
	Kind, Reference string
	DocumentDate    string
	Gross, VATRate  decimal.Decimal
	Amounts         billAmounts
}

func lockBilling(ctx context.Context, tx pgx.Tx, id uuid.UUID) (b lockedBilling, err error) {
	// ล็อกสัญญาก่อนใบวางบิลเหมือนตอนสร้าง
	if _, err = tx.Exec(ctx, `SELECT 1 FROM project.client_contracts WHERE id = (SELECT contract_id FROM finance.ar_billings WHERE id = $1) FOR UPDATE`, id); err != nil {
		return b, err
	}
	err = tx.QueryRow(ctx, `
		SELECT created_by, status, version, doc_no, project_id, contract_id, kind, client_reference, document_date::text, gross_amount, vat_rate, advance_deduct, retention_deduct, vat_amount
		FROM finance.ar_billings WHERE id = $1 FOR UPDATE`, id).
		Scan(&b.Creator, &b.Status, &b.Version, &b.DocNo, &b.Project, &b.Contract, &b.Kind, &b.Reference, &b.DocumentDate, &b.Gross, &b.VATRate, &b.Amounts.Advance, &b.Amounts.Retention, &b.Amounts.VAT)
	if errors.Is(err, pgx.ErrNoRows) {
		err = httpx.ErrNotFound
	}
	return b, err
}

func (b lockedBilling) receivable() decimal.Decimal {
	return b.Gross.Sub(b.Amounts.Advance).Sub(b.Amounts.Retention).Add(b.Amounts.VAT)
}

func (s *Service) UpdateBilling(w http.ResponseWriter, r *http.Request) error {
	in, err := readBilling(w, r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	return s.change(w, r, s.respondBilling, func(tx pgx.Tx, u *auth.User, id uuid.UUID) error {
		b, err := lockBilling(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := b.editable(u, in.Version); err != nil {
			return err
		}
		if in.ContractID != b.Contract {
			return httpx.Invalid(map[string]string{"contractId": "เปลี่ยนสัญญาไม่ได้ โปรดยกเลิกแล้วสร้างใบใหม่"})
		}
		if _, err := billableContract(ctx, tx, in); err != nil {
			return err
		}
		p, err := contractPosition(ctx, tx, b.Contract, id)
		if err != nil {
			return err
		}
		a := p.amounts(in.Kind, in.Gross, in.VATRate)
		if _, err := tx.Exec(ctx, `
			UPDATE finance.ar_billings SET kind = $2, milestone_id = $3, description = $4, gross_amount = $5, advance_deduct = $6, retention_deduct = $7, vat_rate = $8, vat_amount = $9,
			  client_reference = $10, document_date = $11, due_date = $12, version = version + 1 WHERE id = $1`,
			id, in.Kind, in.MilestoneID, in.Description, in.Gross, a.Advance, a.Retention, in.VATRate, a.VAT, in.ClientReference, in.DocumentDate, in.DueDate); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docBilling, id.String(), map[string]any{"doc_no": b.DocNo, "gross": in.Gross})
	})
}

func (s *Service) SubmitBilling(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	return s.command(w, r, s.respondBilling, func(tx pgx.Tx, u *auth.User, id uuid.UUID, version int) error {
		b, err := lockBilling(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := b.editable(u, version); err != nil {
			return err
		}
		if b.Kind == kindProgress && b.Reference == "" {
			return httpx.Invalid(map[string]string{"clientReference": "โปรดระบุเลขที่ใบรับรองงวดงานที่ลูกค้าลงนามก่อนส่งอนุมัติ"})
		}
		p, err := contractPosition(ctx, tx, b.Contract, id)
		if err != nil {
			return err
		}
		if err := p.check(b.Kind, b.Gross); err != nil {
			return err
		}
		if a := p.amounts(b.Kind, b.Gross, b.VATRate); !a.Advance.Equal(b.Amounts.Advance) || !a.Retention.Equal(b.Amounts.Retention) || !a.VAT.Equal(b.Amounts.VAT) {
			return httpx.NewError(http.StatusConflict, "AMOUNTS_CHANGED", "มีบิลอื่นของสัญญานี้ส่งอนุมัติไปแล้ว ยอดหักจึงเปลี่ยน โปรดแก้ไขและบันทึกใหม่")
		}
		if b.receivable().Sign() <= 0 {
			return httpx.Invalid(map[string]string{"gross": "ยอดหลังหักเงินล่วงหน้าและเงินประกันต้องมากกว่า 0"})
		}
		if _, err := tx.Exec(ctx, `UPDATE finance.ar_billings SET status = 'PENDING_APPROVAL', version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docBilling, DocID: id, DocNo: b.DocNo, Title: "วางบิลลูกค้า " + b.DocNo, Variant: "ANY",
			ProjectID: &b.Project, Amount: b.receivable(), RoutedAmount: b.receivable(), CreatedBy: u.ID})
	})
}

func (s *Service) CancelBilling(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	return s.command(w, r, s.respondBilling, func(tx pgx.Tx, u *auth.User, id uuid.UUID, version int) error {
		b, err := lockBilling(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := b.editable(u, version); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE finance.ar_billings SET status = 'CANCELLED', version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "CANCEL", docBilling, id.String(), map[string]any{"doc_no": b.DocNo})
	})
}

func (s *Service) onBillingDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, _ uuid.UUID) error {
	var posting *string
	if outcome == approval.Approved {
		b, err := lockBilling(ctx, tx, id)
		if err != nil {
			return err
		}
		date, err := finance.PostingDate(ctx, tx, b.DocumentDate)
		if err != nil {
			return err
		}
		posting = &date
	}
	if _, err := tx.Exec(ctx, `UPDATE finance.ar_billings SET status = $2, posting_date = $3, version = version + 1 WHERE id = $1`, id, outcome, posting); err != nil || outcome != approval.Approved {
		return err
	}
	return s.startETax(ctx, tx, id)
}

// ---- รับชำระ

type ReceiptInput struct {
	ReceivedOn string          `json:"receivedOn"`
	Amount     decimal.Decimal `json:"amount"`
	WHT        decimal.Decimal `json:"wht"`
	Reference  string          `json:"reference"`
}

// settle ปรับสถานะบิลตามยอดที่รับแล้ว บิลที่ยังไม่มีการรับใช้ผลส่ง e-Tax ครั้งล่าสุด
func settle(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	_, err := tx.Exec(ctx, `
		UPDATE finance.ar_billings b SET version = version + 1, status = CASE
		  WHEN x.received >= b.gross_amount - b.advance_deduct - b.retention_deduct + b.vat_amount THEN 'PAID' WHEN x.received > 0 THEN 'PARTIALLY_PAID'
		  ELSE coalesce((SELECT CASE e.status WHEN 'ISSUED' THEN 'ETAX_ISSUED' WHEN 'FAILED' THEN 'ETAX_FAILED' END FROM integration.etax_submissions e WHERE e.billing_id = b.id ORDER BY e.attempt DESC LIMIT 1), 'APPROVED') END
		FROM (SELECT coalesce(sum(amount + wht_amount), 0) AS received FROM finance.ar_receipts WHERE billing_id = $1 AND voided_at IS NULL) x WHERE b.id = $1`, id)
	return err
}

func (s *Service) CreateBillingReceipt(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in ReceiptInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	f := valid.Fields{}
	f.Check(valid.Date(in.ReceivedOn) && in.ReceivedOn <= db.Today(), "receivedOn", messageNotFuture)
	f.Check(in.Amount.Sign() > 0 && valid.Decimal(in.Amount, 2), "amount", messageMoney)
	f.Check(valid.Decimal(in.WHT, 2), "wht", "ต้องไม่ติดลบและมีทศนิยมไม่เกิน 2 ตำแหน่ง")
	checkNote(f, &in.Reference, "reference")
	if err := f.Err(); err != nil {
		return err
	}
	ctx := r.Context()
	key := struct {
		Billing uuid.UUID
		ReceiptInput
	}{id, in}
	return s.create(w, r, key, s.respondBilling, func(tx pgx.Tx, u *auth.User) (uuid.UUID, error) {
		b, err := lockBilling(ctx, tx, id)
		if err != nil {
			return id, err
		}
		var open bool
		var received decimal.Decimal
		if err := tx.QueryRow(ctx, `
			SELECT status IN `+billedStatuses+` AND status <> 'PAID', coalesce((SELECT sum(amount + wht_amount) FROM finance.ar_receipts WHERE billing_id = $1 AND voided_at IS NULL), 0)
			FROM finance.ar_billings WHERE id = $1`, id).Scan(&open, &received); err != nil {
			return id, err
		}
		if !open {
			return id, httpx.ErrConflict
		}
		if in.ReceivedOn < b.DocumentDate {
			return id, httpx.Invalid(map[string]string{"receivedOn": "วันที่รับเงินต้องไม่ก่อนวันที่วางบิล"})
		}
		if left := b.receivable().Sub(received); in.Amount.Add(in.WHT).GreaterThan(left) {
			return id, httpx.Invalid(map[string]string{"amount": "เงินที่รับรวมภาษีหัก ณ ที่จ่ายต้องไม่เกินยอดค้าง " + left.StringFixed(2) + " บาท"})
		}
		posting, err := finance.PostingDate(ctx, tx, in.ReceivedOn)
		if err != nil {
			return id, err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO finance.ar_receipts (billing_id, project_id, received_on, amount, wht_amount, reference, posting_date, created_by) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			id, b.Project, in.ReceivedOn, in.Amount, in.WHT, in.Reference, posting, u.ID); err != nil {
			return id, err
		}
		if err := settle(ctx, tx, id); err != nil {
			return id, err
		}
		return id, audit.Write(ctx, tx, u.ID, "RECEIVE", docBilling, id.String(), map[string]any{"doc_no": b.DocNo, "amount": in.Amount, "wht": in.WHT, "received_on": in.ReceivedOn})
	})
}

// VoidBillingReceipt ยกเลิกรายการรับเงินที่บันทึกผิด แถวเดิมยังอยู่พร้อมเหตุผล
func (s *Service) VoidBillingReceipt(w http.ResponseWriter, r *http.Request) error {
	receipt, err := httpx.PathID(r, "receiptId")
	if err != nil {
		return err
	}
	in, err := readReason(w, r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	return s.change(w, r, s.respondBilling, func(tx pgx.Tx, u *auth.User, id uuid.UUID) error {
		b, err := lockBilling(ctx, tx, id)
		if err != nil {
			return err
		}
		if b.Version != in.Version {
			return httpx.ErrConflict
		}
		var posting string
		var amount decimal.Decimal
		err = tx.QueryRow(ctx, `UPDATE finance.ar_receipts SET voided_by = $3, voided_at = now(), void_reason = $4 WHERE id = $1 AND billing_id = $2 AND voided_at IS NULL RETURNING posting_date::text, amount`,
			receipt, id, u.ID, in.Reason).Scan(&posting, &amount)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		}
		if err != nil {
			return err
		}
		if closed, err := finance.Closed(ctx, tx, posting); err != nil || closed {
			return errOr(err, errPeriodClosed)
		}
		if err := settle(ctx, tx, id); err != nil {
			return err
		}
		if err := notify.Role(ctx, tx, "ACCOUNTING_MANAGER", "RECEIPT_VOIDED", "ยกเลิกการรับเงินของ "+b.DocNo+" "+amount.StringFixed(2)+" บาท", "/billings/"+id.String()); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "VOID_RECEIPT", docBilling, id.String(), map[string]any{"doc_no": b.DocNo, "amount": amount, "reason": in.Reason})
	})
}

// ---- อายุลูกหนี้และ ECL (TFRS 9)

type AgingRow struct {
	BillingID   uuid.UUID       `json:"billingId"`
	DocNo       string          `json:"docNo"`
	ProjectID   uuid.UUID       `json:"projectId"`
	ProjectCode string          `json:"projectCode"`
	ClientName  string          `json:"clientName"`
	DueDate     string          `json:"dueDate"`
	DaysOverdue int             `json:"daysOverdue"`
	Bucket      string          `json:"bucket"`
	Outstanding decimal.Decimal `json:"outstanding"`
}

type AgingBucket struct {
	Bucket    string          `json:"bucket"`
	Exposure  decimal.Decimal `json:"exposure"`
	LossRate  decimal.Decimal `json:"lossRate"`
	Provision decimal.Decimal `json:"provision"`
}

type AgingReport struct {
	AsOf    string        `json:"asOf"`
	Rows    []AgingRow    `json:"rows"`
	Buckets []AgingBucket `json:"buckets"`
}

var agingBuckets = []string{"CURRENT", "D1_30", "D31_60", "D61_90", "OVER_90"}

// receivables คืนยอดลูกหนี้ที่ลงบัญชีก่อนวัน before และอายุ ณ วันก่อนหน้า
func receivables(ctx context.Context, tx pgx.Tx, before string) ([]AgingRow, error) {
	return db.List[AgingRow](ctx, tx, `
		SELECT x.id, x.doc_no, x.project_id, p.code, p.client_name, x.due_date::text, greatest(x.days, 0),
		  CASE WHEN x.days <= 0 THEN 'CURRENT' WHEN x.days <= 30 THEN 'D1_30' WHEN x.days <= 60 THEN 'D31_60' WHEN x.days <= 90 THEN 'D61_90' ELSE 'OVER_90' END, x.left_amount
		FROM (SELECT b.id, b.doc_no, b.project_id, b.due_date, $1::date - 1 - b.due_date AS days, b.gross_amount - b.advance_deduct - b.retention_deduct + b.vat_amount -
		    coalesce((SELECT sum(r.amount + r.wht_amount) FROM finance.ar_receipts r WHERE r.billing_id = b.id AND r.voided_at IS NULL AND r.posting_date < $1::date), 0) AS left_amount
		  FROM finance.ar_billings b WHERE b.status IN `+billedStatuses+` AND b.posting_date < $1::date) x
		JOIN project.projects p ON p.id = x.project_id WHERE x.left_amount > 0 ORDER BY x.days DESC, x.doc_no`, before)
}

func lossRates(ctx context.Context, tx pgx.Tx) (rates map[string]decimal.Decimal, err error) {
	err = tx.QueryRow(ctx, `SELECT value FROM core.system_control_parameters WHERE key = 'ecl_loss_rates'`).Scan(&rates)
	return rates, err
}

// provisions รวมยอดลูกหนี้ตามช่วงอายุแล้วคูณอัตราผลขาดทุน
func provisions(rows []AgingRow, rates map[string]decimal.Decimal) []AgingBucket {
	total := map[string]decimal.Decimal{}
	for _, r := range rows {
		total[r.Bucket] = total[r.Bucket].Add(r.Outstanding)
	}
	out := make([]AgingBucket, len(agingBuckets))
	for i, b := range agingBuckets {
		out[i] = AgingBucket{Bucket: b, Exposure: total[b], LossRate: rates[b], Provision: percent(total[b], rates[b])}
	}
	return out
}

func (s *Service) GetAging(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	d := AgingReport{AsOf: db.Today()}
	err := s.db.InTx(ctx, auth.Current(ctx).Scope, func(tx pgx.Tx) (err error) {
		tomorrow, _ := time.Parse(time.DateOnly, d.AsOf)
		if d.Rows, err = receivables(ctx, tx, tomorrow.AddDate(0, 0, 1).Format(time.DateOnly)); err != nil {
			return err
		}
		rates, err := lossRates(ctx, tx)
		d.Buckets = provisions(d.Rows, rates)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, d)
}
