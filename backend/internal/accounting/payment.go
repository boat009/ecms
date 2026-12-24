package accounting

import (
	"context"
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
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/valid"
)

var (
	errVendorHold = httpx.NewError(http.StatusUnprocessableEntity, "VENDOR_ON_HOLD", "คู่ค้ารายนี้ยังไม่มีบัญชีธนาคารที่ผ่านการอนุมัติ หรือกำลังรอตรวจบัญชีใหม่ จึงจ่ายเงินไม่ได้")
	errSOD03      = httpx.NewError(http.StatusForbidden, "SOD_03", "ผู้แก้หรืออนุมัติบัญชีธนาคารของคู่ค้า ทำใบจ่ายเงินให้คู่ค้ารายนี้ไม่ได้")
)

type PaymentSummary struct {
	ID         uuid.UUID       `json:"id"`
	DocNo      string          `json:"docNo"`
	VendorID   uuid.UUID       `json:"vendorId"`
	VendorName string          `json:"vendorName"`
	Amount     decimal.Decimal `json:"amount"`
	Invoices   int             `json:"invoices"`
	PayOn      string          `json:"payOn"`
	Note       string          `json:"note"`
	Status     string          `json:"status"`
	CreatedBy  string          `json:"createdBy"`
	CreatedAt  time.Time       `json:"createdAt"`
	CreatorID  uuid.UUID       `json:"-"`
	Version    int             `json:"version"`
}

// ใบจ่ายเงินหนึ่งใบรวมหลายโครงการได้ ผู้ที่ดูได้บางโครงการเห็นเฉพาะใบที่ทุกรายการอยู่ในขอบเขตของตน
const paymentSQL = `
	SELECT p.id, p.doc_no, v.id, v.name, p.amount, (SELECT count(*) FROM finance.ap_payment_lines l WHERE l.payment_id = p.id), p.pay_on::text, p.note, p.status, u.display_name, p.created_at, p.created_by, p.version
	FROM finance.ap_payments p JOIN procurement.vendors v ON v.id = p.vendor_id JOIN iam.users u ON u.id = p.created_by
	WHERE NOT EXISTS (SELECT 1 FROM finance.ap_payment_lines l LEFT JOIN finance.ap_invoices i ON i.id = l.invoice_id WHERE l.payment_id = p.id AND i.id IS NULL)`

func (s *Service) ListPayments(w http.ResponseWriter, r *http.Request) error {
	return list[PaymentSummary](s, w, r, paymentSQL+` ORDER BY p.created_at DESC, p.id LIMIT 500`)
}

type PaymentLine struct {
	InvoiceID   uuid.UUID       `json:"invoiceId"`
	InvoiceNo   string          `json:"invoiceNo"`
	ProjectCode *string         `json:"projectCode"`
	DueDate     string          `json:"dueDate"`
	Payable     decimal.Decimal `json:"payable"`
	Amount      decimal.Decimal `json:"amount"`
	Status      string          `json:"status"`
}

type Payment struct {
	PaymentSummary
	BankCode     string              `json:"bankCode"`
	AccountName  string              `json:"accountName"`
	AccountLast4 string              `json:"accountLast4"`
	ExportID     *uuid.UUID          `json:"exportId"`
	ExportNo     *string             `json:"exportNo"`
	PaidOn       *string             `json:"paidOn"`
	Reference    string              `json:"bankReference"`
	Lines        []PaymentLine       `json:"lines"`
	CanEdit      bool                `json:"canEdit"`
	Route        *approval.RouteView `json:"route"`
}

func (s *Service) respondPayment(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var d Payment
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		found, err := db.List[PaymentSummary](ctx, tx, paymentSQL+` AND p.id = $1`, id)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return httpx.ErrNotFound
		}
		d.PaymentSummary = found[0]
		if err := tx.QueryRow(ctx, `
			SELECT b.bank_code, b.account_name, b.account_no_last4, e.id, e.doc_no, p.paid_on::text, p.bank_reference FROM finance.ap_payments p JOIN procurement.vendor_bank_accounts b ON b.id = p.bank_account_id
			LEFT JOIN finance.bank_exports e ON e.id = p.bank_export_id WHERE p.id = $1`, id).
			Scan(&d.BankCode, &d.AccountName, &d.AccountLast4, &d.ExportID, &d.ExportNo, &d.PaidOn, &d.Reference); err != nil {
			return err
		}
		if d.Lines, err = db.List[PaymentLine](ctx, tx, `
			SELECT i.id, i.invoice_no, p.code, i.due_date::text, i.net_amount + i.vat_amount - i.wht_amount, l.amount, i.match_status
			FROM finance.ap_payment_lines l JOIN finance.ap_invoices i ON i.id = l.invoice_id LEFT JOIN project.projects p ON p.id = i.project_id WHERE l.payment_id = $1 ORDER BY i.due_date, i.invoice_no`, id); err != nil {
			return err
		}
		d.CanEdit = d.CreatorID == u.ID && draftStatus(d.Status)
		d.Route, err = approval.LatestRoute(ctx, tx, docPayment, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, status, d)
}

func (s *Service) GetPayment(w http.ResponseWriter, r *http.Request) error {
	return get(s.respondPayment)(w, r)
}

type PaymentLineInput struct {
	InvoiceID uuid.UUID       `json:"invoiceId"`
	Amount    decimal.Decimal `json:"amount"`
}

type PaymentInput struct {
	VendorID uuid.UUID          `json:"vendorId"`
	PayOn    string             `json:"payOn"`
	Note     string             `json:"note"`
	Lines    []PaymentLineInput `json:"lines"`
	Version  int                `json:"version"`
}

func readPayment(w http.ResponseWriter, r *http.Request) (in PaymentInput, err error) {
	if err = httpx.Decode(w, r, &in); err != nil {
		return in, err
	}
	f := valid.Fields{}
	checkNote(f, &in.Note, "note")
	f.Check(valid.Date(in.PayOn) && in.PayOn >= db.Today(), "payOn", "วันที่จ่ายต้องไม่ก่อนวันนี้")
	f.Check(len(in.Lines) > 0 && len(in.Lines) <= 200, "lines", "เลือกใบแจ้งหนี้ 1 ถึง 200 ใบ")
	seen := map[uuid.UUID]bool{}
	for i, l := range in.Lines {
		key := fmt.Sprintf("lines.%d.amount", i)
		f.Check(l.Amount.Sign() > 0 && valid.Decimal(l.Amount, 2), key, messageMoney)
		f.Check(!seen[l.InvoiceID], key, "มีใบแจ้งหนี้นี้แล้ว")
		seen[l.InvoiceID] = true
	}
	return in, f.Err()
}

// bankKeepers คือผู้ที่เคยแก้หรืออนุมัติบัญชีธนาคารของคู่ค้า ซึ่ง SOD-03 ห้ามทำหรืออนุมัติจ่ายเงินให้คู่ค้ารายนี้
func bankKeepers(ctx context.Context, tx pgx.Tx, vendor uuid.UUID) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, `
		SELECT changed_by FROM procurement.vendor_bank_accounts WHERE vendor_id = $1
		UNION SELECT s.decided_by FROM core.approval_requests r JOIN core.approval_slots s ON s.request_id = r.id WHERE r.doc_type = 'VENDOR' AND r.doc_id = $1 AND s.status = 'APPROVED'`, vendor)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// payTo ล็อกคู่ค้าไม่ให้เปลี่ยนบัญชีระหว่างทำรายการ แล้วคืนบัญชีธนาคารที่ใช้จ่ายได้
func payTo(ctx context.Context, tx pgx.Tx, vendor uuid.UUID) (account uuid.UUID, name string, err error) {
	var status string
	err = tx.QueryRow(ctx, `SELECT status, name FROM procurement.vendors WHERE id = $1 FOR SHARE`, vendor).Scan(&status, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return account, name, httpx.Invalid(map[string]string{"vendorId": "โปรดเลือกคู่ค้า"})
	}
	if err != nil {
		return account, name, err
	}
	err = tx.QueryRow(ctx, `SELECT id FROM procurement.vendor_bank_accounts WHERE vendor_id = $1 AND status = 'ACTIVE'`, vendor).Scan(&account)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && status != "ACTIVE" {
		err = errVendorHold
	}
	return account, name, err
}

// checkLines ล็อกใบแจ้งหนี้และตรวจว่าจ่ายได้: คู่ค้าเดียวกัน ผ่าน 3-Way Match และไม่เกินยอดที่ยังไม่อยู่ในใบจ่ายอื่น
func checkLines(ctx context.Context, tx pgx.Tx, payment, vendor uuid.UUID, lines []PaymentLineInput) (total decimal.Decimal, err error) {
	ids := make([]uuid.UUID, len(lines))
	for i, l := range lines {
		ids[i] = l.InvoiceID
	}
	if _, err := tx.Exec(ctx, `SELECT 1 FROM finance.ap_invoices WHERE id = ANY ($1) ORDER BY id FOR UPDATE`, ids); err != nil {
		return total, err
	}
	type open struct {
		ID, Vendor uuid.UUID
		Status     string
		Left       decimal.Decimal
	}
	found, err := db.List[open](ctx, tx, `
		SELECT i.id, i.vendor_id, i.match_status, i.net_amount + i.vat_amount - i.wht_amount - coalesce((
		  SELECT sum(l.amount) FROM finance.ap_payment_lines l JOIN finance.ap_payments p ON p.id = l.payment_id
		  WHERE l.invoice_id = i.id AND p.id <> $2 AND p.status NOT IN ('REJECTED','CANCELLED')), 0)
		FROM finance.ap_invoices i WHERE i.id = ANY ($1)`, ids, payment)
	if err != nil {
		return total, err
	}
	invoices := map[uuid.UUID]open{}
	for _, o := range found {
		invoices[o.ID] = o
	}
	f := valid.Fields{}
	for i, l := range lines {
		key, o := fmt.Sprintf("lines.%d.amount", i), invoices[l.InvoiceID]
		f.Check(o.Vendor == vendor, key, "ไม่ใช่ใบแจ้งหนี้ของคู่ค้ารายนี้")
		f.Check(slices.Contains([]string{"MATCHED", "UNLOCKED"}, o.Status), key, "ใบแจ้งหนี้ยังไม่ผ่าน 3-Way Match")
		f.Check(l.Amount.LessThanOrEqual(o.Left), key, "จ่ายได้ไม่เกิน "+o.Left.StringFixed(2)+" บาท")
		total = total.Add(l.Amount)
	}
	return total, f.Err()
}

func saveLines(ctx context.Context, tx pgx.Tx, payment uuid.UUID, lines []PaymentLineInput) error {
	b := &pgx.Batch{}
	b.Queue(`DELETE FROM finance.ap_payment_lines WHERE payment_id = $1`, payment)
	for _, l := range lines {
		b.Queue(`INSERT INTO finance.ap_payment_lines (payment_id, invoice_id, amount) VALUES ($1, $2, $3)`, payment, l.InvoiceID, l.Amount)
	}
	return tx.SendBatch(ctx, b).Close()
}

func (s *Service) CreatePayment(w http.ResponseWriter, r *http.Request) error {
	in, err := readPayment(w, r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	return s.create(w, r, in, s.respondPayment, func(tx pgx.Tx, u *auth.User) (id uuid.UUID, err error) {
		account, _, err := payTo(ctx, tx, in.VendorID)
		if err != nil {
			return id, err
		}
		keepers, err := bankKeepers(ctx, tx, in.VendorID)
		if err != nil {
			return id, err
		}
		if slices.Contains(keepers, u.ID) {
			return id, errSOD03
		}
		total, err := checkLines(ctx, tx, uuid.Nil, in.VendorID, in.Lines)
		if err != nil {
			return id, err
		}
		docNo, err := db.NextDocNo(ctx, tx, "PV")
		if err != nil {
			return id, err
		}
		if err := tx.QueryRow(ctx, `INSERT INTO finance.ap_payments (doc_no, vendor_id, bank_account_id, amount, pay_on, note, created_by) VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
			docNo, in.VendorID, account, total, in.PayOn, in.Note, u.ID).Scan(&id); err != nil {
			return id, err
		}
		if err := saveLines(ctx, tx, id, in.Lines); err != nil {
			return id, err
		}
		return id, audit.Write(ctx, tx, u.ID, "CREATE", docPayment, id.String(), map[string]any{"doc_no": docNo, "amount": total})
	})
}

type lockedPayment struct {
	header
	DocNo   string
	Vendor  uuid.UUID
	Account uuid.UUID
	Amount  decimal.Decimal
	Lines   []PaymentLineInput
}

func lockPayment(ctx context.Context, tx pgx.Tx, id uuid.UUID) (p lockedPayment, err error) {
	err = tx.QueryRow(ctx, `SELECT created_by, status, version, doc_no, vendor_id, bank_account_id, amount FROM finance.ap_payments WHERE id = $1 FOR UPDATE`, id).
		Scan(&p.Creator, &p.Status, &p.Version, &p.DocNo, &p.Vendor, &p.Account, &p.Amount)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, httpx.ErrNotFound
	}
	if err != nil {
		return p, err
	}
	p.Lines, err = db.List[PaymentLineInput](ctx, tx, `SELECT invoice_id, amount FROM finance.ap_payment_lines WHERE payment_id = $1`, id)
	return p, err
}

// UpdatePayment แก้ฉบับร่าง เปลี่ยนคู่ค้าไม่ได้ และใช้บัญชีธนาคารล่าสุดของคู่ค้าเสมอ
func (s *Service) UpdatePayment(w http.ResponseWriter, r *http.Request) error {
	in, err := readPayment(w, r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	return s.change(w, r, s.respondPayment, func(tx pgx.Tx, u *auth.User, id uuid.UUID) error {
		p, err := lockPayment(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := p.editable(u, in.Version); err != nil {
			return err
		}
		if in.VendorID != p.Vendor {
			return httpx.Invalid(map[string]string{"vendorId": "เปลี่ยนคู่ค้าไม่ได้ โปรดยกเลิกแล้วสร้างใบใหม่"})
		}
		account, _, err := payTo(ctx, tx, p.Vendor)
		if err != nil {
			return err
		}
		total, err := checkLines(ctx, tx, id, p.Vendor, in.Lines)
		if err != nil {
			return err
		}
		if err := saveLines(ctx, tx, id, in.Lines); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE finance.ap_payments SET bank_account_id = $2, amount = $3, pay_on = $4, note = $5, version = version + 1 WHERE id = $1`, id, account, total, in.PayOn, in.Note); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docPayment, id.String(), map[string]any{"doc_no": p.DocNo, "amount": total})
	})
}

func (s *Service) SubmitPayment(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	return s.command(w, r, s.respondPayment, func(tx pgx.Tx, u *auth.User, id uuid.UUID, version int) error {
		p, err := lockPayment(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := p.editable(u, version); err != nil {
			return err
		}
		account, vendor, err := payTo(ctx, tx, p.Vendor)
		if err != nil {
			return err
		}
		if _, err := checkLines(ctx, tx, id, p.Vendor, p.Lines); err != nil {
			return err
		}
		keepers, err := bankKeepers(ctx, tx, p.Vendor)
		if err != nil {
			return err
		}
		if slices.Contains(keepers, u.ID) {
			return errSOD03
		}
		if _, err := tx.Exec(ctx, `UPDATE finance.ap_payments SET status = 'PENDING_APPROVAL', bank_account_id = $2, version = version + 1 WHERE id = $1`, id, account); err != nil {
			return err
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docPayment, DocID: id, DocNo: p.DocNo, Title: "จ่ายเงิน " + vendor, Variant: "ANY",
			Amount: p.Amount, RoutedAmount: p.Amount, CreatedBy: u.ID, Excluded: keepers})
	})
}

func (s *Service) CancelPayment(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	return s.command(w, r, s.respondPayment, func(tx pgx.Tx, u *auth.User, id uuid.UUID, version int) error {
		p, err := lockPayment(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := p.editable(u, version); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE finance.ap_payments SET status = 'CANCELLED', version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "CANCEL", docPayment, id.String(), map[string]any{"doc_no": p.DocNo})
	})
}

// onPaymentDecided ตรวจบัญชีธนาคารซ้ำก่อนอนุมัติ เพราะบัญชีอาจถูกขอเปลี่ยนระหว่างรอ (FR-3.1 พักจ่ายเงิน)
func (s *Service) onPaymentDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, _ uuid.UUID) error {
	if outcome == approval.Approved {
		p, err := lockPayment(ctx, tx, id)
		if err != nil {
			return err
		}
		account, _, err := payTo(ctx, tx, p.Vendor)
		if err != nil {
			return err
		}
		if account != p.Account {
			return httpx.NewError(http.StatusUnprocessableEntity, "BANK_CHANGED", "บัญชีธนาคารของคู่ค้าเปลี่ยนไปหลังส่งอนุมัติ โปรดส่งกลับให้ผู้จัดทำตรวจใหม่")
		}
	}
	_, err := tx.Exec(ctx, `UPDATE finance.ap_payments SET status = $2, version = version + 1 WHERE id = $1`, id, outcome)
	return err
}
