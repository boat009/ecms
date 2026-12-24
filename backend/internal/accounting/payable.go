package accounting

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
	"ecms/backend/internal/platform/notify"
	"ecms/backend/internal/platform/valid"
)

var errSOD07 = httpx.NewError(http.StatusForbidden, "SOD_07", "ผู้ตรวจรับของบันทึกใบแจ้งหนี้ของใบรับของนั้นไม่ได้")

// InvoiceSummary คือเจ้าหนี้หนึ่งรายการ มาจากใบแจ้งหนี้ตาม PO หรือระบบตั้งให้จากใบเบิกงวดและใบคืนเงินประกัน
type InvoiceSummary struct {
	ID           uuid.UUID       `json:"id"`
	InvoiceNo    string          `json:"invoiceNo"`
	Source       string          `json:"source"`
	SourceID     uuid.UUID       `json:"sourceId"`
	SourceDocNo  string          `json:"sourceDocNo"`
	VendorID     uuid.UUID       `json:"vendorId"`
	VendorName   string          `json:"vendorName"`
	VendorOnHold bool            `json:"vendorOnHold"`
	ProjectCode  *string         `json:"projectCode"`
	Net          decimal.Decimal `json:"net"`
	VAT          decimal.Decimal `json:"vat"`
	WHT          decimal.Decimal `json:"wht"`
	Payable      decimal.Decimal `json:"payable"`
	InPayment    decimal.Decimal `json:"inPayment"`
	Approved     decimal.Decimal `json:"approved"`
	Open         decimal.Decimal `json:"open"`
	DocumentDate string          `json:"documentDate"`
	PostingDate  string          `json:"postingDate"`
	DueDate      string          `json:"dueDate"`
	Status       string          `json:"status"`
	CreatedBy    string          `json:"createdBy"`
	CreatedAt    time.Time       `json:"createdAt"`
	CreatorID    uuid.UUID       `json:"-"`
	Version      int             `json:"version"`
	ProjectID    *uuid.UUID      `json:"-"`
}

// จ่ายเงินให้คู่ค้าได้เมื่อคู่ค้าใช้งานอยู่และมีบัญชีธนาคารที่ผ่านการอนุมัติ (TOA #14)
const vendorReady = `(v.status = 'ACTIVE' AND EXISTS (SELECT 1 FROM procurement.vendor_bank_accounts b WHERE b.vendor_id = v.id AND b.status = 'ACTIVE'))`

const invoiceSQL = `
	SELECT i.id, i.invoice_no, CASE WHEN i.po_id IS NOT NULL THEN 'PO' WHEN i.ipc_id IS NOT NULL THEN 'IPC' ELSE 'RETENTION' END,
	  coalesce(i.po_id, i.ipc_id, i.retention_release_id), coalesce(o.doc_no, i.invoice_no), v.id, v.name, NOT ` + vendorReady + `, p.code,
	  i.net_amount, i.vat_amount, i.wht_amount, i.net_amount + i.vat_amount - i.wht_amount, x.pending, x.approved,
	  i.net_amount + i.vat_amount - i.wht_amount - x.pending - x.approved,
	  i.document_date::text, i.posting_date::text, i.due_date::text, i.match_status, u.display_name, i.created_at, i.created_by, i.version, i.project_id
	FROM finance.ap_invoices i JOIN procurement.vendors v ON v.id = i.vendor_id JOIN iam.users u ON u.id = i.created_by
	LEFT JOIN procurement.purchase_orders o ON o.id = i.po_id LEFT JOIN project.projects p ON p.id = i.project_id
	CROSS JOIN LATERAL (
	  SELECT coalesce(sum(l.amount) FILTER (WHERE y.status IN ('DRAFT','PENDING_APPROVAL','RETURNED')), 0) AS pending,
	    coalesce(sum(l.amount) FILTER (WHERE y.status IN ('APPROVED','EXPORTED_LOCKED','PAID')), 0) AS approved
	  FROM finance.ap_payment_lines l JOIN finance.ap_payments y ON y.id = l.payment_id WHERE l.invoice_id = i.id) x`

func (s *Service) ListInvoices(w http.ResponseWriter, r *http.Request) error {
	return list[InvoiceSummary](s, w, r, invoiceSQL+` ORDER BY i.created_at DESC, i.id LIMIT 1000`)
}

type InvoiceLine struct {
	POLineID    uuid.UUID       `json:"poLineId"`
	ItemCode    string          `json:"itemCode"`
	ItemName    string          `json:"itemName"`
	Unit        string          `json:"unit"`
	UnitPrice   decimal.Decimal `json:"unitPrice"`
	ReceivedQty decimal.Decimal `json:"receivedQty"`
	Qty         decimal.Decimal `json:"qty"`
	Amount      decimal.Decimal `json:"amount"`
}

type InvoiceReceipt struct {
	ID           uuid.UUID `json:"id"`
	DocNo        string    `json:"docNo"`
	Kind         string    `json:"kind"`
	DocumentDate string    `json:"documentDate"`
	ReceivedBy   string    `json:"receivedBy"`
}

type InvoicePayment struct {
	ID     uuid.UUID       `json:"id"`
	DocNo  string          `json:"docNo"`
	Status string          `json:"status"`
	Amount decimal.Decimal `json:"amount"`
	PayOn  string          `json:"payOn"`
}

type Invoice struct {
	InvoiceSummary
	ReceivedAmount *decimal.Decimal    `json:"receivedAmount"`
	HoldReason     *string             `json:"holdReason"`
	UnlockReason   *string             `json:"unlockReason"`
	CancelReason   *string             `json:"cancelReason"`
	Lines          []InvoiceLine       `json:"lines"`
	Receipts       []InvoiceReceipt    `json:"receipts"`
	Payments       []InvoicePayment    `json:"payments"`
	Actions        []string            `json:"actions"`
	Route          *approval.RouteView `json:"route"`
}

func (s *Service) respondInvoice(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	d := Invoice{Actions: []string{}}
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		found, err := db.List[InvoiceSummary](ctx, tx, invoiceSQL+` WHERE i.id = $1`, id)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return httpx.ErrNotFound
		}
		d.InvoiceSummary = found[0]
		if err := tx.QueryRow(ctx, `SELECT received_amount, hold_reason, unlock_reason, cancel_reason FROM finance.ap_invoices WHERE id = $1`, id).
			Scan(&d.ReceivedAmount, &d.HoldReason, &d.UnlockReason, &d.CancelReason); err != nil {
			return err
		}
		if d.Lines, err = db.List[InvoiceLine](ctx, tx, `
			SELECT l.po_line_id, i.code, trim(i.name || ' ' || i.spec), i.unit, p.unit_price, l.received_qty, l.qty, l.amount
			FROM finance.ap_invoice_lines l JOIN procurement.po_lines p ON p.id = l.po_line_id JOIN inventory.items i ON i.id = p.item_id WHERE l.invoice_id = $1 ORDER BY p.line_no`, id); err != nil {
			return err
		}
		if d.Receipts, err = db.List[InvoiceReceipt](ctx, tx, `
			SELECT g.id, g.doc_no, g.kind, g.document_date::text, u.display_name FROM finance.invoice_receipts x JOIN procurement.goods_receipts g ON g.id = x.gr_id
			JOIN iam.users u ON u.id = g.received_by WHERE x.invoice_id = $1 ORDER BY g.doc_no`, id); err != nil {
			return err
		}
		if d.Payments, err = db.List[InvoicePayment](ctx, tx, `
			SELECT p.id, p.doc_no, p.status, l.amount, p.pay_on::text FROM finance.ap_payment_lines l JOIN finance.ap_payments p ON p.id = l.payment_id WHERE l.invoice_id = $1 ORDER BY p.created_at`, id); err != nil {
			return err
		}
		if d.Route, err = approval.LatestRoute(ctx, tx, docMatch, id, u.ID); err != nil {
			return err
		}
		waiting := d.Route != nil && d.Route.Status == "PENDING"
		if u.Can("ap_payment", "UPDATE") && !waiting {
			if d.Status == "ON_HOLD_MATCH" {
				d.Actions = append(d.Actions, "UNLOCK")
			}
			if d.Source == "PO" && d.Status != "CANCELLED" && d.InPayment.IsZero() && d.Approved.IsZero() {
				d.Actions = append(d.Actions, "CANCEL")
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, status, d)
}

func (s *Service) GetInvoice(w http.ResponseWriter, r *http.Request) error {
	return get(s.respondInvoice)(w, r)
}

// ---- ใบสั่งซื้อที่รับของแล้วแต่ยังไม่ตั้งหนี้

type OpenReceiptLine struct {
	POLineID  uuid.UUID       `json:"poLineId"`
	ItemCode  string          `json:"itemCode"`
	ItemName  string          `json:"itemName"`
	Unit      string          `json:"unit"`
	Qty       decimal.Decimal `json:"qty"`   // ติดลบเมื่อเป็นใบคืนผู้ขาย
	Value     decimal.Decimal `json:"value"` // ตามราคาใน PO
	receipt   uuid.UUID
	tolerance decimal.Decimal
}

type OpenReceipt struct {
	ID           uuid.UUID         `json:"id"`
	DocNo        string            `json:"docNo"`
	Kind         string            `json:"kind"`
	DocumentDate string            `json:"documentDate"`
	ReceivedBy   string            `json:"receivedBy"`
	Mine         bool              `json:"mine"`
	Lines        []OpenReceiptLine `json:"lines"`
	order        uuid.UUID
	receiver     uuid.UUID
}

type MatchableOrder struct {
	ID          uuid.UUID       `json:"id"`
	DocNo       string          `json:"docNo"`
	VendorID    uuid.UUID       `json:"vendorId"`
	VendorName  string          `json:"vendorName"`
	ProjectCode *string         `json:"projectCode"`
	CreditDays  int             `json:"creditDays"`
	VATRate     decimal.Decimal `json:"vatRate"`
	Receipts    []OpenReceipt   `json:"receipts"`
	project     *uuid.UUID
}

// openReceipts คืนใบรับของที่ลงบัญชีแล้วและยังไม่อยู่ในใบแจ้งหนี้ใด ใบที่รอตรวจส่วนรับเกินยังตั้งหนี้ไม่ได้
func openReceipts(ctx context.Context, tx pgx.Tx, user uuid.UUID, where string, args ...any) ([]OpenReceipt, error) {
	rows, err := tx.Query(ctx, `
		SELECT g.id, g.doc_no, g.kind, g.document_date::text, u.display_name, g.po_id, g.received_by FROM procurement.goods_receipts g JOIN iam.users u ON u.id = g.received_by
		WHERE g.status = 'POSTED' AND NOT EXISTS (SELECT 1 FROM finance.invoice_receipts x WHERE x.gr_id = g.id) AND `+where+` ORDER BY g.doc_no`, args...)
	if err != nil {
		return nil, err
	}
	receipts, err := pgx.AppendRows([]OpenReceipt{}, rows, func(row pgx.CollectableRow) (g OpenReceipt, err error) {
		err = row.Scan(&g.ID, &g.DocNo, &g.Kind, &g.DocumentDate, &g.ReceivedBy, &g.order, &g.receiver)
		g.Mine, g.Lines = g.receiver == user, []OpenReceiptLine{}
		return g, err
	})
	if err != nil {
		return nil, err
	}
	index, ids := map[uuid.UUID]int{}, make([]uuid.UUID, len(receipts))
	for i, g := range receipts {
		index[g.ID], ids[i] = i, g.ID
	}
	// มูลค่าใบคืนในคลังเป็นต้นทุนเฉลี่ย แต่ผู้ขายลดหนี้ให้ตามราคาใน PO
	rows, err = tx.Query(ctx, `
		SELECT l.gr_id, l.po_line_id, i.code, trim(i.name || ' ' || i.spec), i.unit, i.qty_tolerance_pct,
		  CASE g.kind WHEN 'RECEIPT' THEN l.qty ELSE -l.qty END, CASE g.kind WHEN 'RECEIPT' THEN l.value ELSE -round(l.qty * p.unit_price, 2) END
		FROM procurement.gr_lines l JOIN procurement.goods_receipts g ON g.id = l.gr_id JOIN procurement.po_lines p ON p.id = l.po_line_id JOIN inventory.items i ON i.id = p.item_id
		WHERE l.gr_id = ANY ($1) ORDER BY p.line_no`, ids)
	if err != nil {
		return nil, err
	}
	var l OpenReceiptLine
	_, err = pgx.ForEachRow(rows, []any{&l.receipt, &l.POLineID, &l.ItemCode, &l.ItemName, &l.Unit, &l.tolerance, &l.Qty, &l.Value}, func() error {
		g := &receipts[index[l.receipt]]
		g.Lines = append(g.Lines, l)
		return nil
	})
	return receipts, err
}

func matchableOrders(ctx context.Context, tx pgx.Tx, ids []uuid.UUID) ([]MatchableOrder, error) {
	rows, err := tx.Query(ctx, `
		SELECT o.id, o.doc_no, v.id, v.name, p.code, v.credit_days, round(o.vat_amount * 100 / o.total_amount, 2), o.project_id
		FROM procurement.purchase_orders o JOIN procurement.vendors v ON v.id = o.vendor_id LEFT JOIN project.projects p ON p.id = o.project_id
		WHERE o.id = ANY ($1) ORDER BY o.doc_no`, ids)
	if err != nil {
		return nil, err
	}
	return pgx.AppendRows([]MatchableOrder{}, rows, func(row pgx.CollectableRow) (o MatchableOrder, err error) {
		err = row.Scan(&o.ID, &o.DocNo, &o.VendorID, &o.VendorName, &o.ProjectCode, &o.CreditDays, &o.VATRate, &o.project)
		return o, err
	})
}

func (s *Service) ListMatchable(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var orders []MatchableOrder
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		receipts, err := openReceipts(ctx, tx, u.ID, `true`)
		if err != nil {
			return err
		}
		byOrder := map[uuid.UUID][]OpenReceipt{}
		ids := []uuid.UUID{}
		for _, g := range receipts {
			if byOrder[g.order] == nil {
				ids = append(ids, g.order)
			}
			byOrder[g.order] = append(byOrder[g.order], g)
		}
		orders, err = matchableOrders(ctx, tx, ids)
		for i := range orders {
			orders[i].Receipts = byOrder[orders[i].ID]
		}
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, orders)
}

// ---- บันทึกใบแจ้งหนี้

type InvoiceLineInput struct {
	POLineID uuid.UUID       `json:"poLineId"`
	Qty      decimal.Decimal `json:"qty"`
	Amount   decimal.Decimal `json:"amount"`
}

type InvoiceInput struct {
	POID         uuid.UUID          `json:"poId"`
	InvoiceNo    string             `json:"invoiceNo"`
	DocumentDate string             `json:"documentDate"`
	DueDate      string             `json:"dueDate"`
	ReceiptIDs   []uuid.UUID        `json:"receiptIds"`
	Lines        []InvoiceLineInput `json:"lines"`
	VAT          decimal.Decimal    `json:"vat"`
	WHT          decimal.Decimal    `json:"wht"`
}

func (in *InvoiceInput) validate() error {
	f := valid.Fields{}
	f.Text(&in.InvoiceNo, "invoiceNo", "โปรดระบุเลขที่ใบแจ้งหนี้ของผู้ขาย")
	f.Check(valid.Date(in.DocumentDate) && in.DocumentDate <= db.Today(), "documentDate", messageNotFuture)
	f.Check(valid.Date(in.DueDate) && in.DueDate >= in.DocumentDate, "dueDate", "วันครบกำหนดต้องไม่ก่อนวันที่ใบแจ้งหนี้")
	f.Check(len(in.ReceiptIDs) > 0, "receiptIds", "เลือกใบรับของอย่างน้อย 1 ใบ")
	f.Check(len(in.Lines) > 0, "lines", "ต้องมีอย่างน้อย 1 รายการ")
	f.Check(valid.Decimal(in.VAT, 2), "vat", "ต้องไม่ติดลบและมีทศนิยมไม่เกิน 2 ตำแหน่ง")
	f.Check(valid.Decimal(in.WHT, 2), "wht", "ต้องไม่ติดลบและมีทศนิยมไม่เกิน 2 ตำแหน่ง")
	seen := map[uuid.UUID]bool{}
	for i, l := range in.Lines {
		key := fmt.Sprintf("lines.%d.", i)
		f.Check(l.Qty.Sign() > 0 && valid.Decimal(l.Qty, 4), key+"qty", "จำนวนต้องมากกว่า 0 และมีทศนิยมไม่เกิน 4 ตำแหน่ง")
		f.Check(valid.Decimal(l.Amount, 2), key+"amount", "ต้องไม่ติดลบและมีทศนิยมไม่เกิน 2 ตำแหน่ง")
		f.Check(!seen[l.POLineID], key+"qty", "มีรายการนี้แล้ว")
		seen[l.POLineID] = true
	}
	return f.Err()
}

type tolerance struct{ Pct, Max decimal.Decimal }

func readTolerance(ctx context.Context, tx pgx.Tx) (t tolerance, err error) {
	err = tx.QueryRow(ctx, `
		SELECT (SELECT value #>> '{}' FROM core.system_control_parameters WHERE key = 'match_price_tolerance_pct')::numeric,
		  (SELECT value #>> '{}' FROM core.system_control_parameters WHERE key = 'match_price_tolerance_max')::numeric`).Scan(&t.Pct, &t.Max)
	return t, err
}

type receivedLine struct {
	Name            string
	Qty, Value, Pct decimal.Decimal
}

// match เทียบใบแจ้งหนี้กับของที่รับและราคาใน PO (FR-5.1) คืนเหตุผลที่ต้องพักจ่าย ว่างแปลว่าผ่าน
// ปริมาณเทียบรายบรรทัด ส่วนราคาเทียบยอดรวมของปริมาณที่เรียกเก็บ เพื่อไม่ให้ส่วนต่างปริมาณที่ยอมรับได้ถูกนับซ้ำเป็นส่วนต่างราคา
func match(received map[uuid.UUID]receivedLine, order []uuid.UUID, in InvoiceInput, vatRate decimal.Decimal, t tolerance) (reasons []string) {
	billed := map[uuid.UUID]InvoiceLineInput{}
	net, expected := decimal.Zero, decimal.Zero
	for _, l := range in.Lines {
		billed[l.POLineID] = l
		net = net.Add(l.Amount)
	}
	for _, id := range order {
		got, bill := received[id], billed[id]
		if got.Qty.Sign() > 0 {
			expected = expected.Add(got.Value.Mul(bill.Qty).Div(got.Qty))
		}
		if !finance.WithinQtyTolerance(got.Qty, bill.Qty, got.Pct) {
			reasons = append(reasons, fmt.Sprintf("%s รับ %s เรียกเก็บ %s", got.Name, got.Qty, bill.Qty))
		}
	}
	expected = expected.Round(2)
	if !finance.WithinPriceTolerance(expected, net, t.Pct, t.Max) {
		reasons = append(reasons, fmt.Sprintf("ยอดตาม PO %s เรียกเก็บ %s ต่าง %s บาท", expected.StringFixed(2), net.StringFixed(2), net.Sub(expected).StringFixed(2)))
	}
	if vat := net.Mul(vatRate).Div(decimal.NewFromInt(100)).Round(2); in.VAT.Sub(vat).Abs().GreaterThan(decimal.NewFromInt(1)) {
		reasons = append(reasons, fmt.Sprintf("VAT ตามอัตราใน PO %s เรียกเก็บ %s บาท", vat.StringFixed(2), in.VAT.StringFixed(2)))
	}
	return reasons
}

func (s *Service) CreateInvoice(w http.ResponseWriter, r *http.Request) error {
	var in InvoiceInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx := r.Context()
	return s.create(w, r, in, s.respondInvoice, func(tx pgx.Tx, u *auth.User) (id uuid.UUID, err error) {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM procurement.goods_receipts WHERE id = ANY ($1) ORDER BY id FOR UPDATE`, in.ReceiptIDs); err != nil {
			return id, err
		}
		receipts, err := openReceipts(ctx, tx, u.ID, `g.id = ANY ($1) AND g.po_id = $2`, in.ReceiptIDs, in.POID)
		if err != nil {
			return id, err
		}
		if len(receipts) != len(in.ReceiptIDs) {
			return id, httpx.Invalid(map[string]string{"receiptIds": "มีใบรับของที่ตั้งหนี้แล้ว รอตรวจส่วนที่รับเกิน หรือไม่ใช่ของ PO นี้ โปรดเลือกใหม่"})
		}
		received, order := map[uuid.UUID]receivedLine{}, []uuid.UUID{}
		for _, g := range receipts {
			if g.Mine {
				return id, errSOD07
			}
			for _, l := range g.Lines {
				got, seen := received[l.POLineID]
				if !seen {
					order = append(order, l.POLineID)
				}
				received[l.POLineID] = receivedLine{l.ItemName, got.Qty.Add(l.Qty), got.Value.Add(l.Value), l.tolerance}
			}
		}
		net, value := decimal.Zero, decimal.Zero
		for i, l := range in.Lines {
			if _, ok := received[l.POLineID]; !ok {
				return id, httpx.Invalid(map[string]string{fmt.Sprintf("lines.%d.qty", i): "รายการนี้ไม่อยู่ในใบรับของที่เลือก"})
			}
			net = net.Add(l.Amount)
		}
		for _, got := range received {
			value = value.Add(got.Value)
		}
		if net.Sign() <= 0 {
			return id, httpx.Invalid(map[string]string{"lines": "ยอดก่อน VAT ต้องมากกว่า 0"})
		}
		if in.WHT.GreaterThan(net) {
			return id, httpx.Invalid(map[string]string{"wht": "ภาษีหัก ณ ที่จ่ายต้องไม่เกินยอดก่อน VAT"})
		}
		orders, err := matchableOrders(ctx, tx, []uuid.UUID{in.POID})
		if err != nil {
			return id, err
		}
		if len(orders) == 0 {
			return id, httpx.Invalid(map[string]string{"poId": "โปรดเลือกใบสั่งซื้อ"})
		}
		limits, err := readTolerance(ctx, tx)
		if err != nil {
			return id, err
		}
		o, status := orders[0], "MATCHED"
		var hold *string
		if reasons := match(received, order, in, o.VATRate, limits); len(reasons) > 0 {
			text := strings.Join(reasons, " / ")
			status, hold = "ON_HOLD_MATCH", &text
		}
		posting, err := finance.PostingDate(ctx, tx, in.DocumentDate)
		if err != nil {
			return id, err
		}
		err = tx.QueryRow(ctx, `
			INSERT INTO finance.ap_invoices (vendor_id, project_id, invoice_no, po_id, net_amount, vat_amount, wht_amount, received_amount, document_date, posting_date, due_date, match_status, hold_reason, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14) RETURNING id`,
			o.VendorID, o.project, in.InvoiceNo, o.ID, net, in.VAT, in.WHT, value, in.DocumentDate, posting, in.DueDate, status, hold, u.ID).Scan(&id)
		if db.Violates(err, "ap_invoices_no_duplicate") {
			return id, httpx.Invalid(map[string]string{"invoiceNo": "ผู้ขายรายนี้มีใบแจ้งหนี้เลขนี้แล้ว"})
		}
		if err != nil {
			return id, err
		}
		b := &pgx.Batch{}
		for _, g := range receipts {
			b.Queue(`INSERT INTO finance.invoice_receipts (invoice_id, gr_id) VALUES ($1, $2)`, id, g.ID)
		}
		for _, l := range in.Lines {
			b.Queue(`INSERT INTO finance.ap_invoice_lines (invoice_id, po_line_id, received_qty, qty, amount) VALUES ($1, $2, $3, $4, $5)`, id, l.POLineID, received[l.POLineID].Qty, l.Qty, l.Amount)
		}
		if err := tx.SendBatch(ctx, b).Close(); err != nil {
			return id, err
		}
		if hold != nil {
			if err := notify.Role(ctx, tx, "ACCOUNTING_MANAGER", "MATCH_ON_HOLD", "พักจ่ายใบแจ้งหนี้ "+in.InvoiceNo+" ไม่ผ่าน 3-Way Match", "/payables/"+id.String()); err != nil {
				return id, err
			}
		}
		return id, audit.Write(ctx, tx, u.ID, "CREATE", docInvoice, id.String(), map[string]any{"invoice_no": in.InvoiceNo, "po": o.DocNo, "net": net, "status": status, "hold_reason": hold})
	})
}

type lockedInvoice struct {
	header
	No, Source, Vendor, PostingDate string
	ProjectID                       *uuid.UUID
	Net                             decimal.Decimal
	Used                            bool
}

func lockInvoice(ctx context.Context, tx pgx.Tx, id uuid.UUID) (i lockedInvoice, err error) {
	err = tx.QueryRow(ctx, `
		SELECT i.created_by, i.match_status, i.version, i.invoice_no, CASE WHEN i.po_id IS NULL THEN 'SYSTEM' ELSE 'PO' END, v.name, i.posting_date::text, i.project_id, i.net_amount
		FROM finance.ap_invoices i JOIN procurement.vendors v ON v.id = i.vendor_id WHERE i.id = $1 FOR UPDATE OF i`, id).
		Scan(&i.Creator, &i.Status, &i.Version, &i.No, &i.Source, &i.Vendor, &i.PostingDate, &i.ProjectID, &i.Net)
	if errors.Is(err, pgx.ErrNoRows) {
		return i, httpx.ErrNotFound
	}
	if err != nil {
		return i, err
	}
	err = tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM finance.ap_payment_lines l JOIN finance.ap_payments p ON p.id = l.payment_id WHERE l.invoice_id = $1 AND p.status NOT IN ('REJECTED','CANCELLED'))
		  OR EXISTS (SELECT 1 FROM core.approval_requests WHERE doc_type = $2 AND doc_id = $1 AND status = 'PENDING')`, id, docMatch).Scan(&i.Used)
	return i, err
}

// UnlockInvoice ขอปลดล็อกใบที่ไม่ผ่าน 3-Way Match ตาม TOA #20
func (s *Service) UnlockInvoice(w http.ResponseWriter, r *http.Request) error {
	in, err := readReason(w, r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	return s.change(w, r, s.respondInvoice, func(tx pgx.Tx, u *auth.User, id uuid.UUID) error {
		i, err := lockInvoice(ctx, tx, id)
		if err != nil {
			return err
		}
		if i.Version != in.Version || i.Status != "ON_HOLD_MATCH" || i.Used {
			return httpx.ErrConflict
		}
		if _, err := tx.Exec(ctx, `UPDATE finance.ap_invoices SET unlock_reason = $2, version = version + 1 WHERE id = $1`, id, in.Reason); err != nil {
			return err
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docMatch, DocID: id, DocNo: i.No, Title: "ปลดล็อก 3-Way Match ใบแจ้งหนี้ " + i.No + " " + i.Vendor, Variant: "ANY",
			ProjectID: i.ProjectID, Amount: i.Net, RoutedAmount: i.Net, CreatedBy: u.ID})
	})
}

func (s *Service) onMatchDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, _ uuid.UUID) error {
	_, err := tx.Exec(ctx, `UPDATE finance.ap_invoices SET match_status = CASE WHEN $2 THEN 'UNLOCKED' ELSE match_status END, version = version + 1 WHERE id = $1`, id, outcome == approval.Approved)
	return err
}

// CancelInvoice ยกเลิกใบที่บันทึกผิดและคืนใบรับของให้ตั้งหนี้ใหม่
func (s *Service) CancelInvoice(w http.ResponseWriter, r *http.Request) error {
	in, err := readReason(w, r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	return s.change(w, r, s.respondInvoice, func(tx pgx.Tx, u *auth.User, id uuid.UUID) error {
		i, err := lockInvoice(ctx, tx, id)
		if err != nil {
			return err
		}
		if i.Source != "PO" {
			return httpx.ErrForbidden
		}
		if i.Version != in.Version || i.Status == "CANCELLED" || i.Used {
			return httpx.ErrConflict
		}
		if closed, err := finance.Closed(ctx, tx, i.PostingDate); err != nil || closed {
			return errOr(err, errPeriodClosed)
		}
		if _, err := tx.Exec(ctx, `UPDATE finance.ap_invoices SET match_status = 'CANCELLED', cancel_reason = $2, version = version + 1 WHERE id = $1`, id, in.Reason); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM finance.invoice_receipts WHERE invoice_id = $1`, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "CANCEL", docInvoice, id.String(), map[string]any{"invoice_no": i.No, "reason": in.Reason})
	})
}

func errOr(err, fallback error) error {
	if err != nil {
		return err
	}
	return fallback
}
