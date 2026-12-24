package procurement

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
	docPO       = "PO"
	docPOSingle = "PO_SINGLE_SOURCE"

	tagNotLowest = "NOT_LOWEST"
	tagAmended   = "AMENDED"
	tagOverPR    = "OVER_PR"
)

var (
	errVoidReceived = httpx.NewError(http.StatusConflict, "PO_RECEIVED", "PO นี้มีการรับของแล้วจึงยกเลิกไม่ได้ โปรดใช้คำสั่งปิดยอด (Short-Close) แทน")
	errPOSoD03      = httpx.NewError(http.StatusForbidden, "SOD_03", "ผู้ที่เคยแก้บัญชีธนาคารของคู่ค้ารายนี้ออก PO ให้คู่ค้ารายเดียวกันไม่ได้")
)

type OrderLineInput struct {
	PRLineID  uuid.UUID       `json:"prLineId"`
	Qty       decimal.Decimal `json:"qty"`
	UnitPrice decimal.Decimal `json:"unitPrice"`
}

type Quotation struct {
	VendorID   uuid.UUID       `json:"vendorId"`
	Total      decimal.Decimal `json:"total"`
	ValidUntil *string         `json:"validUntil"`
}

type OrderInput struct {
	PRID               uuid.UUID        `json:"prId"`
	VendorID           uuid.UUID        `json:"vendorId"`
	PaymentTerms       string           `json:"paymentTerms"`
	DeliveryDate       string           `json:"deliveryDate"`
	VATRate            int              `json:"vatRate"`
	SingleSource       bool             `json:"singleSource"`
	SingleSourceReason string           `json:"singleSourceReason"`
	Lines              []OrderLineInput `json:"lines"`
	Quotations         []Quotation      `json:"quotations"`
	Reason             string           `json:"reason"`
	Version            int              `json:"version"`
}

func (in *OrderInput) validate() error {
	f := valid.Fields{}
	f.Check(in.PRID != uuid.Nil, "prId", "โปรดเลือกใบขอซื้อ")
	f.Check(in.VendorID != uuid.Nil, "vendorId", "โปรดเลือกคู่ค้า")
	f.Text(&in.PaymentTerms, "paymentTerms", "โปรดระบุเงื่อนไขชำระเงิน")
	f.Check(valid.Date(in.DeliveryDate), "deliveryDate", "โปรดระบุวันส่งมอบ")
	f.Check(in.DeliveryDate >= db.Today(), "deliveryDate", "วันส่งมอบต้องไม่ก่อนวันนี้")
	f.Check(in.VATRate == 0 || in.VATRate == 7, "vatRate", "เลือก VAT 0% หรือ 7%")
	f.Check(len(in.Lines) > 0, "lines", "ต้องมีอย่างน้อย 1 รายการ")
	seen := map[uuid.UUID]bool{}
	for i, l := range in.Lines {
		f.Check(l.Qty.Sign() > 0 && valid.Decimal(l.Qty, 4), fmt.Sprintf("lines.%d.qty", i), "จำนวนต้องมากกว่า 0 และมีทศนิยมไม่เกิน 4 ตำแหน่ง")
		f.Check(l.UnitPrice.Sign() > 0 && valid.Decimal(l.UnitPrice, 6), fmt.Sprintf("lines.%d.unitPrice", i), "ราคาต้องมากกว่า 0 และมีทศนิยมไม่เกิน 6 ตำแหน่ง")
		f.Check(!seen[l.PRLineID], fmt.Sprintf("lines.%d.qty", i), "มีรายการนี้แล้ว")
		seen[l.PRLineID] = true
	}
	if in.SingleSource {
		f.Text(&in.SingleSourceReason, "singleSourceReason", "โปรดระบุเหตุผลที่ไม่มีคู่เทียบ")
		in.Quotations = nil
	} else {
		in.SingleSourceReason = ""
		f.Check(len(in.Quotations) > 0, "quotations", "ต้องมีราคาคู่เทียบอย่างน้อย 1 ราย หรือเลือกสั่งซื้อแบบไม่มีคู่เทียบ")
	}
	quoted := map[uuid.UUID]bool{in.VendorID: true}
	for i, q := range in.Quotations {
		f.Check(q.VendorID != uuid.Nil && !quoted[q.VendorID], fmt.Sprintf("quotations.%d.vendorId", i), "เลือกคู่เทียบที่ไม่ซ้ำกันและไม่ใช่คู่ค้าที่สั่งซื้อ")
		f.Check(q.Total.Sign() > 0 && valid.Decimal(q.Total, 2), fmt.Sprintf("quotations.%d.total", i), "ราคารวมต้องมากกว่า 0 และมีทศนิยมไม่เกิน 2 ตำแหน่ง")
		f.Check(q.ValidUntil == nil || valid.Date(*q.ValidUntil), fmt.Sprintf("quotations.%d.validUntil", i), "วันที่ไม่ถูกต้อง")
		quoted[q.VendorID] = true
	}
	return f.Err()
}

// ---- อ่านข้อมูล

type OrderSummary struct {
	ID           uuid.UUID        `json:"id"`
	DocNo        string           `json:"docNo"`
	Revision     int              `json:"revision"`
	PRDocNo      string           `json:"prDocNo"`
	VendorName   string           `json:"vendorName"`
	ProjectCode  *string          `json:"projectCode"`
	DeliverTo    string           `json:"deliverTo"`
	DeliveryDate string           `json:"deliveryDate"`
	SingleSource bool             `json:"singleSource"`
	Total        *decimal.Decimal `json:"total"`
	Status       string           `json:"status"`
	CreatedBy    string           `json:"createdBy"`
	CreatedAt    time.Time        `json:"createdAt"`
}

const orderSummarySQL = `
	SELECT o.id, o.doc_no, o.revision, r.doc_no, v.name, p.code, w.name, o.delivery_date::text, o.is_single_source, o.total_amount, o.status, u.display_name, o.created_at
	FROM procurement.purchase_orders o JOIN procurement.purchase_requisitions r ON r.id = o.pr_id JOIN procurement.vendors v ON v.id = o.vendor_id
	JOIN inventory.warehouses w ON w.id = o.deliver_to LEFT JOIN project.projects p ON p.id = o.project_id JOIN iam.users u ON u.id = o.created_by`

func (s *Service) ListOrders(w http.ResponseWriter, r *http.Request) error {
	u := auth.Current(r.Context())
	var out []OrderSummary
	err := s.db.InTx(r.Context(), u.Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[OrderSummary](r.Context(), tx, orderSummarySQL+` ORDER BY o.created_at DESC, o.id LIMIT 300`)
		return err
	})
	if err != nil {
		return err
	}
	if u.HidesCost {
		for i := range out {
			out[i].Total = nil
		}
	}
	return httpx.JSON(w, http.StatusOK, out)
}

type OrderLine struct {
	ID          uuid.UUID        `json:"id"`
	PRLineID    uuid.UUID        `json:"prLineId"`
	ItemID      uuid.UUID        `json:"itemId"`
	ItemCode    string           `json:"itemCode"`
	ItemName    string           `json:"itemName"`
	Unit        string           `json:"unit"`
	Qty         decimal.Decimal  `json:"qty"`
	ReceivedQty decimal.Decimal  `json:"receivedQty"`
	UnitPrice   *decimal.Decimal `json:"unitPrice"`
	Amount      *decimal.Decimal `json:"amount"`
}

type OrderQuotation struct {
	VendorID   uuid.UUID       `json:"vendorId"`
	VendorName string          `json:"vendorName"`
	Total      decimal.Decimal `json:"total"`
	ValidUntil *string         `json:"validUntil"`
}

type OrderRevision struct {
	Revision  int              `json:"revision"`
	Total     *decimal.Decimal `json:"total"`
	Reason    string           `json:"reason"`
	CreatedBy string           `json:"createdBy"`
	CreatedAt time.Time        `json:"createdAt"`
}

// OrderBudget ให้ผู้อนุมัติเห็นงบคงเหลือและใบขอซื้อที่อนุมัติแล้วแต่ยังไม่ออก PO (SDS หมวด 8 ข้อ 3)
type OrderBudget struct {
	Remaining        decimal.Decimal `json:"remaining"`
	Required         decimal.Decimal `json:"required"`
	OpenRequisitions decimal.Decimal `json:"openRequisitions"`
}

type Order struct {
	OrderSummary
	PRID               uuid.UUID           `json:"prId"`
	PRKind             string              `json:"prKind"`
	VendorID           uuid.UUID           `json:"vendorId"`
	VendorCode         string              `json:"vendorCode"`
	WBSCode            *string             `json:"wbsCode"`
	WBSName            *string             `json:"wbsName"`
	PaymentTerms       string              `json:"paymentTerms"`
	SingleSourceReason *string             `json:"singleSourceReason"`
	VAT                *decimal.Decimal    `json:"vat"`
	CloseReason        *string             `json:"closeReason"`
	Version            int                 `json:"version"`
	Lines              []OrderLine         `json:"lines"`
	Quotations         []OrderQuotation    `json:"quotations"`
	Revisions          []OrderRevision     `json:"revisions"`
	Receipts           []ReceiptSummary    `json:"receipts"`
	Budget             *OrderBudget        `json:"budget"`
	Actions            []string            `json:"actions"`
	Route              *approval.RouteView `json:"route"`
}

func (s *Service) GetOrder(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondOrder(w, r, http.StatusOK, id)
}

func (s *Service) respondOrder(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var o Order
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		list, err := db.List[OrderSummary](ctx, tx, orderSummarySQL+` WHERE o.id = $1`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return httpx.ErrNotFound
		}
		o.OrderSummary = list[0]
		if err := tx.QueryRow(ctx, `
			SELECT o.pr_id, r.kind, o.vendor_id, v.code, w.code, w.name_th, o.payment_terms, o.single_source_reason, o.vat_amount, o.close_reason, o.version
			FROM procurement.purchase_orders o JOIN procurement.purchase_requisitions r ON r.id = o.pr_id JOIN procurement.vendors v ON v.id = o.vendor_id
			LEFT JOIN project.wbs_codes w ON w.id = r.wbs_id WHERE o.id = $1`, id).
			Scan(&o.PRID, &o.PRKind, &o.VendorID, &o.VendorCode, &o.WBSCode, &o.WBSName, &o.PaymentTerms, &o.SingleSourceReason, &o.VAT, &o.CloseReason, &o.Version); err != nil {
			return err
		}
		if o.Lines, err = db.List[OrderLine](ctx, tx, `
			SELECT l.id, l.pr_line_id, i.id, i.code, i.name || ' ' || i.spec, i.unit, l.qty, l.received_qty, l.unit_price, l.amount
			FROM procurement.po_lines l JOIN inventory.items i ON i.id = l.item_id WHERE l.po_id = $1 ORDER BY l.line_no`, id); err != nil {
			return err
		}
		if o.Quotations, err = db.List[OrderQuotation](ctx, tx, `
			SELECT v.id, v.name, q.total_amount, q.valid_until::text FROM procurement.quotations q JOIN procurement.vendors v ON v.id = q.vendor_id
			WHERE q.po_id = $1 ORDER BY q.total_amount, v.name`, id); err != nil {
			return err
		}
		if o.Revisions, err = db.List[OrderRevision](ctx, tx, `
			SELECT r.revision, (r.snapshot ->> 'total')::numeric, r.reason, u.display_name, r.created_at
			FROM procurement.po_revisions r JOIN iam.users u ON u.id = r.created_by WHERE r.po_id = $1 ORDER BY r.revision DESC`, id); err != nil {
			return err
		}
		if o.Receipts, err = db.List[ReceiptSummary](ctx, tx, receiptSummarySQL+` WHERE g.po_id = $1 ORDER BY g.created_at DESC`, id); err != nil {
			return err
		}
		docType := docPO
		if o.SingleSource {
			docType = docPOSingle
		}
		if o.Route, err = approval.LatestRoute(ctx, tx, docType, id, u.ID); err != nil {
			return err
		}
		if !u.HidesCost && slices.Contains([]string{"DRAFT", "PENDING_APPROVAL", "RETURNED"}, o.Status) {
			if o.Budget, err = orderBudget(ctx, tx, id); err != nil {
				return err
			}
		}
		o.Actions = orderActions(u, o.Status, o.Revision, len(o.Receipts) > 0)
		return nil
	})
	if err != nil {
		return err
	}
	if u.HidesCost {
		o.Total, o.VAT, o.Quotations = nil, nil, []OrderQuotation{}
		for i := range o.Lines {
			o.Lines[i].UnitPrice, o.Lines[i].Amount = nil, nil
		}
		for i := range o.Revisions {
			o.Revisions[i].Total = nil
		}
	}
	return httpx.JSON(w, status, o)
}

// orderActions คือคำสั่งที่ผู้ใช้ทำกับ PO ได้ในสถานะปัจจุบัน หน้าเว็บใช้เลือกปุ่ม และแต่ละคำสั่งตรวจซ้ำอีกครั้ง
func orderActions(u *auth.User, status string, revision int, received bool) []string {
	out := []string{}
	if u.Can("po", "UPDATE") {
		switch status {
		case "DRAFT", "RETURNED":
			out = append(out, "EDIT", "SUBMIT")
			if revision > 0 {
				out = append(out, "WITHDRAW_AMENDMENT")
			} else {
				out = append(out, "CANCEL")
			}
		case "APPROVED", "PARTIALLY_RECEIVED":
			out = append(out, "AMEND")
		}
	}
	if u.Can("po", "VOID") {
		switch {
		case status == "APPROVED" && !received:
			out = append(out, "VOID")
		case status == "PARTIALLY_RECEIVED":
			out = append(out, "SHORT_CLOSE")
		}
	}
	return out
}

func orderBudget(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*OrderBudget, error) {
	o, err := loadOrder(ctx, tx, id, false)
	if err != nil {
		return nil, err
	}
	b := &OrderBudget{}
	if o.ProjectID == nil {
		after, err := hqConsumption(ctx, tx, o.PRID, id)
		if err != nil {
			return nil, err
		}
		err = tx.QueryRow(ctx, `
			SELECT b.amount - b.consumed, $2 - r.budget_consumed, 0::numeric FROM procurement.purchase_requisitions r JOIN cost.hq_inventory_budgets b ON b.id = r.hq_budget_id WHERE r.id = $1`,
			o.PRID, after).Scan(&b.Remaining, &b.Required, &b.OpenRequisitions)
		return b, err
	}
	b.Required = o.outstanding().Sub(o.Committed)
	err = tx.QueryRow(ctx, `
		SELECT b.control_budget - b.committed - b.uninstalled - b.actual, (
		  SELECT coalesce(sum(round(l.est_unit_price * greatest(l.qty - coalesce((
		      SELECT sum(x.qty) FROM procurement.po_lines x JOIN procurement.purchase_orders o ON o.id = x.po_id WHERE x.pr_line_id = l.id AND `+effectiveOrder+`), 0), 0), 2)), 0)
		  FROM procurement.purchase_requisitions r JOIN procurement.pr_lines l ON l.pr_id = r.id
		  WHERE r.project_id = b.project_id AND r.wbs_id = b.wbs_id AND r.status = 'APPROVED' AND r.id <> $3)
		FROM cost.project_budgets b WHERE b.project_id = $1 AND b.wbs_id = $2`, o.ProjectID, o.WBSID, o.PRID).Scan(&b.Remaining, &b.OpenRequisitions)
	return b, err
}

// ---- ใบขอซื้อที่พร้อมออก PO

type OrderableLine struct {
	PRLineID  uuid.UUID       `json:"prLineId"`
	ItemCode  string          `json:"itemCode"`
	ItemName  string          `json:"itemName"`
	Unit      string          `json:"unit"`
	Qty       decimal.Decimal `json:"qty"`
	Remaining decimal.Decimal `json:"remaining"`
	EstPrice  decimal.Decimal `json:"estUnitPrice"`
}

type Orderable struct {
	PRID        uuid.UUID       `json:"prId"`
	DocNo       string          `json:"docNo"`
	Kind        string          `json:"kind"`
	ProjectCode *string         `json:"projectCode"`
	Purpose     string          `json:"purpose"`
	NeededBy    string          `json:"neededBy"`
	OverBudget  bool            `json:"overBudget"`
	Lines       []OrderableLine `json:"lines"`
}

// ordered คือจำนวนที่ PO อื่นของบรรทัดเดียวกันถือไว้ รวมฉบับร่าง PO สองใบจึงสั่งของก้อนเดียวกันไม่ได้
const lineOrdered = `coalesce((SELECT sum(x.qty) FROM procurement.po_lines x JOIN procurement.purchase_orders o ON o.id = x.po_id
	WHERE x.pr_line_id = l.id AND o.status NOT IN ('REJECTED','VOIDED','CANCELLED')), 0)`

type Seller struct {
	ID         uuid.UUID `json:"id"`
	Code       string    `json:"code"`
	Name       string    `json:"name"`
	CreditDays int       `json:"creditDays"`
}

// ListSellers คืนเฉพาะข้อมูลที่ใช้เลือกคู่ค้าในใบสั่งซื้อ เพราะจัดซื้ออาวุโสไม่มีสิทธิ์อ่านทะเบียนคู่ค้าตาม SRS
func (s *Service) ListSellers(w http.ResponseWriter, r *http.Request) error {
	var out []Seller
	err := s.db.InTx(r.Context(), auth.Current(r.Context()).Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[Seller](r.Context(), tx, `
			SELECT id, code, name, credit_days FROM procurement.vendors WHERE status IN ('ACTIVE','ON_HOLD_BANK') AND vendor_type <> 'SUBCONTRACTOR' ORDER BY code`)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

func (s *Service) ListOrderable(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	out := []Orderable{}
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		type row struct {
			PRID        uuid.UUID
			DocNo, Kind string
			ProjectCode *string
			Purpose     string
			NeededBy    string
			OverBudget  bool
			OrderableLine
		}
		rows, err := tx.Query(ctx, `
			SELECT r.id, r.doc_no, r.kind, p.code, r.purpose, r.needed_by::text, r.over_budget, l.id, i.code, i.name || ' ' || i.spec, i.unit, l.qty, l.qty - `+lineOrdered+`, l.est_unit_price
			FROM procurement.purchase_requisitions r JOIN procurement.pr_lines l ON l.pr_id = r.id JOIN inventory.items i ON i.id = l.item_id
			LEFT JOIN project.projects p ON p.id = r.project_id
			WHERE r.status = 'APPROVED' ORDER BY r.needed_by, r.id, l.line_no`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var x row
			l := &x.OrderableLine
			if err := rows.Scan(&x.PRID, &x.DocNo, &x.Kind, &x.ProjectCode, &x.Purpose, &x.NeededBy, &x.OverBudget, &l.PRLineID, &l.ItemCode, &l.ItemName, &l.Unit, &l.Qty, &l.Remaining, &l.EstPrice); err != nil {
				return err
			}
			if l.Remaining.Sign() <= 0 {
				continue
			}
			if n := len(out); n == 0 || out[n-1].PRID != x.PRID {
				out = append(out, Orderable{PRID: x.PRID, DocNo: x.DocNo, Kind: x.Kind, ProjectCode: x.ProjectCode, Purpose: x.Purpose, NeededBy: x.NeededBy, OverBudget: x.OverBudget})
			}
			out[len(out)-1].Lines = append(out[len(out)-1].Lines, *l)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// ---- เขียนข้อมูล

type orderLine struct {
	ID       uuid.UUID       `json:"id"`
	LineNo   int             `json:"lineNo"`
	PRLineID uuid.UUID       `json:"prLineId"`
	ItemID   uuid.UUID       `json:"itemId"`
	Qty      decimal.Decimal `json:"qty"`
	Received decimal.Decimal `json:"-"`
	Price    decimal.Decimal `json:"unitPrice"`
	Amount   decimal.Decimal `json:"amount"`
	PRQty    decimal.Decimal `json:"-"`
}

// outstanding คือมูลค่าที่ยังไม่ได้รับของบรรทัดนี้
func (l orderLine) outstanding() decimal.Decimal {
	return l.Price.Mul(decimal.Max(l.Qty.Sub(l.Received), decimal.Zero)).Round(2)
}

type lockedOrder struct {
	ID, PRID, VendorID, WarehouseID uuid.UUID
	ProjectID, WBSID                *uuid.UUID
	DocNo, PRDocNo, Status          string
	Revision, Version               int
	SingleSource                    bool
	Total, Committed                decimal.Decimal
	PROverBudget                    bool
	PRTotal                         decimal.Decimal
	PRCreator                       uuid.UUID
	Lines                           []orderLine
}

func (o *lockedOrder) outstanding() decimal.Decimal {
	sum := decimal.Zero
	for _, l := range o.Lines {
		sum = sum.Add(l.outstanding())
	}
	return sum
}

func (o *lockedOrder) fullyReceived() bool {
	return !slices.ContainsFunc(o.Lines, func(l orderLine) bool { return l.Received.LessThan(l.Qty) })
}

func (o *lockedOrder) docType() string {
	if o.SingleSource {
		return docPOSingle
	}
	return docPO
}

func (o *lockedOrder) variant() string {
	if o.ProjectID == nil {
		return "HQ"
	}
	return "SITE"
}

// loadOrder อ่าน PO เมื่อ lock เป็นจริงจะล็อกใบขอซื้อก่อนแล้วจึงล็อก PO ทุกคำสั่งใช้ลำดับนี้
func loadOrder(ctx context.Context, tx pgx.Tx, id uuid.UUID, lock bool) (*lockedOrder, error) {
	o := &lockedOrder{ID: id}
	forUpdate := ""
	if lock {
		forUpdate = " FOR UPDATE OF o"
		if _, err := tx.Exec(ctx, `
			SELECT 1 FROM procurement.purchase_requisitions WHERE id = (SELECT pr_id FROM procurement.purchase_orders WHERE id = $1) FOR UPDATE`, id); err != nil {
			return nil, err
		}
	}
	err := tx.QueryRow(ctx, `
		SELECT o.pr_id, o.vendor_id, o.deliver_to, o.project_id, r.wbs_id, o.doc_no, r.doc_no, o.status, o.revision, o.version, o.is_single_source,
		  o.total_amount, o.committed_amount, r.over_budget, r.total_amount, r.created_by
		FROM procurement.purchase_orders o JOIN procurement.purchase_requisitions r ON r.id = o.pr_id WHERE o.id = $1`+forUpdate, id).
		Scan(&o.PRID, &o.VendorID, &o.WarehouseID, &o.ProjectID, &o.WBSID, &o.DocNo, &o.PRDocNo, &o.Status, &o.Revision, &o.Version, &o.SingleSource,
			&o.Total, &o.Committed, &o.PROverBudget, &o.PRTotal, &o.PRCreator)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	o.Lines, err = db.List[orderLine](ctx, tx, `
		SELECT l.id, l.line_no, l.pr_line_id, l.item_id, l.qty, l.received_qty, l.unit_price, l.amount, p.qty
		FROM procurement.po_lines l JOIN procurement.pr_lines p ON p.id = l.pr_line_id WHERE l.po_id = $1 ORDER BY l.item_id`, id)
	return o, err
}

func lockOrder(ctx context.Context, tx pgx.Tx, id uuid.UUID, version int, statuses ...string) (*lockedOrder, error) {
	o, err := loadOrder(ctx, tx, id, true)
	if err != nil {
		return nil, err
	}
	if o.Version != version || !slices.Contains(statuses, o.Status) {
		return nil, httpx.ErrConflict
	}
	return o, nil
}

func (s *Service) CreateOrder(w http.ResponseWriter, r *http.Request) error {
	var in OrderInput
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
			var status string
			var project *uuid.UUID
			err = tx.QueryRow(ctx, `SELECT status, project_id FROM procurement.purchase_requisitions WHERE id = $1 FOR UPDATE`, in.PRID).Scan(&status, &project)
			if errors.Is(err, pgx.ErrNoRows) || err == nil && status != "APPROVED" {
				return id, httpx.Invalid(map[string]string{"prId": "ใบขอซื้อนี้ยังไม่ได้รับอนุมัติ หรือออก PO ครบแล้ว"})
			}
			if err != nil {
				return id, err
			}
			docNo, err := db.NextDocNo(ctx, tx, "PO")
			if err != nil {
				return id, err
			}
			// ยอดจริงคำนวณใน saveOrder
			if err := tx.QueryRow(ctx, `
				INSERT INTO procurement.purchase_orders (doc_no, pr_id, vendor_id, deliver_to, project_id, payment_terms, delivery_date, total_amount, created_by)
				SELECT $1, $2, $3, w.id, $4, $5, $6, 1, $7 FROM inventory.warehouses w WHERE CASE WHEN $4::uuid IS NULL THEN w.kind = 'HQ' ELSE w.kind = 'SITE' AND w.project_id = $4 END
				RETURNING id`, docNo, in.PRID, in.VendorID, project, in.PaymentTerms, in.DeliveryDate, u.ID).Scan(&id); err != nil {
				if db.Violates(err, "purchase_orders_vendor_id_fkey") {
					return id, httpx.Invalid(map[string]string{"vendorId": "ไม่พบคู่ค้านี้"})
				}
				return id, err
			}
			if err := s.saveOrder(ctx, tx, u, id, in, false); err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docPO, id.String(), map[string]any{"doc_no": docNo, "pr_id": in.PRID})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondOrder(w, r, http.StatusCreated, id)
}

// saveOrder บันทึกหัวเอกสาร บรรทัด และคู่เทียบ amending ยอมให้จำนวนเกินใบขอซื้อ เพราะการแก้ไขหลังอนุมัติผ่านเส้นทาง TOA ใหม่ทั้งหมด
func (s *Service) saveOrder(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, in OrderInput, amending bool) error {
	f := valid.Fields{}
	var usable, changedBank bool
	err := tx.QueryRow(ctx, `
		SELECT status IN ('ACTIVE','ON_HOLD_BANK') AND vendor_type <> 'SUBCONTRACTOR',
		  EXISTS (SELECT 1 FROM procurement.vendor_bank_accounts b WHERE b.vendor_id = v.id AND b.changed_by = $2)
		FROM procurement.vendors v WHERE id = $1`, in.VendorID, u.ID).Scan(&usable, &changedBank)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	if changedBank {
		return errPOSoD03
	}
	f.Check(usable, "vendorId", "คู่ค้านี้ยังไม่เปิดใช้งาน หรือไม่ใช่ผู้ขายวัสดุ")

	type prLine struct {
		ID, ItemID     uuid.UUID
		LineNo         int
		Free, Received decimal.Decimal
	}
	list, err := db.List[prLine](ctx, tx, `
		SELECT l.id, l.item_id, l.line_no, l.qty - coalesce((SELECT sum(x.qty) FROM procurement.po_lines x JOIN procurement.purchase_orders o ON o.id = x.po_id
		    WHERE x.pr_line_id = l.id AND o.id <> $2 AND o.status NOT IN ('REJECTED','VOIDED','CANCELLED')), 0),
		  coalesce((SELECT received_qty FROM procurement.po_lines WHERE po_id = $2 AND pr_line_id = l.id), 0)
		FROM procurement.pr_lines l WHERE l.pr_id = $1`, in.PRID, id)
	if err != nil {
		return err
	}
	lines := map[uuid.UUID]prLine{}
	for _, l := range list {
		lines[l.ID] = l
	}
	total := decimal.Zero
	keep := []uuid.UUID{}
	for i, l := range in.Lines {
		pl, ok := lines[l.PRLineID]
		field := fmt.Sprintf("lines.%d.qty", i)
		f.Check(ok, field, "ไม่พบรายการนี้ในใบขอซื้อ")
		f.Check(!ok || amending || l.Qty.LessThanOrEqual(pl.Free), field, "ใบขอซื้อเหลือให้สั่งได้ "+decimal.Max(pl.Free, decimal.Zero).String())
		f.Check(!ok || l.Qty.GreaterThanOrEqual(pl.Received), field, "รับของแล้ว "+pl.Received.String()+" จึงลดต่ำกว่านี้ไม่ได้")
		total = total.Add(l.UnitPrice.Mul(l.Qty).Round(2))
		keep = append(keep, l.PRLineID)
	}
	for i, q := range in.Quotations {
		var known bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM procurement.vendors WHERE id = $1)`, q.VendorID).Scan(&known); err != nil {
			return err
		}
		f.Check(known, fmt.Sprintf("quotations.%d.vendorId", i), "ไม่พบคู่ค้านี้")
	}
	f.Check(total.Sign() > 0, "lines", "ยอดรวมต้องมากกว่า 0")
	f.Check(valid.Decimal(total, 2), "lines", "ยอดรวมสูงเกินไป")
	if err := f.Err(); err != nil {
		return err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE procurement.purchase_orders SET vendor_id = $2, payment_terms = $3, delivery_date = $4, is_single_source = $5, single_source_reason = nullif($6, ''),
		  total_amount = $7, vat_amount = $8, version = version + 1 WHERE id = $1`,
		id, in.VendorID, in.PaymentTerms, in.DeliveryDate, in.SingleSource, in.SingleSourceReason, total, total.Mul(decimal.New(int64(in.VATRate), -2)).Round(2)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM procurement.po_lines WHERE po_id = $1 AND pr_line_id <> ALL ($2)`, id, keep); err != nil {
		if db.Violates(err, "gr_lines_po_line_id_fkey") || db.Violates(err, "gr_exceptions_po_line_id_fkey") {
			return httpx.Invalid(map[string]string{"lines": "ลบรายการที่เคยรับของแล้วไม่ได้"})
		}
		return err
	}
	for _, l := range in.Lines {
		if _, err := tx.Exec(ctx, `
			INSERT INTO procurement.po_lines (po_id, line_no, pr_line_id, item_id, wbs_id, qty, unit_price, amount)
			SELECT $1, $2, $3, $4, r.wbs_id, $5, $6, $7 FROM procurement.purchase_requisitions r WHERE r.id = $8
			ON CONFLICT (po_id, pr_line_id) DO UPDATE SET qty = excluded.qty, unit_price = excluded.unit_price, amount = excluded.amount`,
			id, lines[l.PRLineID].LineNo, l.PRLineID, lines[l.PRLineID].ItemID, l.Qty, l.UnitPrice, l.UnitPrice.Mul(l.Qty).Round(2), in.PRID); err != nil {
			return err
		}
	}
	return saveQuotations(ctx, tx, id, in.Quotations)
}

func saveQuotations(ctx context.Context, tx pgx.Tx, id uuid.UUID, list []Quotation) error {
	if _, err := tx.Exec(ctx, `DELETE FROM procurement.quotations WHERE po_id = $1`, id); err != nil {
		return err
	}
	for _, q := range list {
		if _, err := tx.Exec(ctx, `
			INSERT INTO procurement.quotations (po_id, vendor_id, total_amount, valid_until, created_by)
			SELECT $1, $2, $3, $4, created_by FROM procurement.purchase_orders WHERE id = $1`, id, q.VendorID, q.Total, q.ValidUntil); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) UpdateOrder(w http.ResponseWriter, r *http.Request) error {
	return s.changeOrder(w, r, func(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, in OrderInput) error {
		o, err := lockOrder(ctx, tx, id, in.Version, "DRAFT", "RETURNED")
		if err != nil {
			return err
		}
		if err := o.checkFixed(in); err != nil {
			return err
		}
		if err := s.saveOrder(ctx, tx, u, id, in, o.Revision > 0); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docPO, id.String(), map[string]any{"doc_no": o.DocNo})
	})
}

func (s *Service) changeOrder(w http.ResponseWriter, r *http.Request, change func(context.Context, pgx.Tx, *auth.User, uuid.UUID, OrderInput) error) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in OrderInput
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
	return s.respondOrder(w, r, http.StatusOK, id)
}

// checkFixed ใบขอซื้อต้นทางเปลี่ยนไม่ได้ และเปลี่ยนคู่ค้าไม่ได้เมื่อเคยรับของแล้ว
func (o *lockedOrder) checkFixed(in OrderInput) error {
	f := valid.Fields{}
	f.Check(in.PRID == o.PRID, "prId", "เปลี่ยนใบขอซื้อไม่ได้")
	received := slices.ContainsFunc(o.Lines, func(l orderLine) bool { return l.Received.Sign() > 0 })
	f.Check(in.VendorID == o.VendorID || !received, "vendorId", "รับของจากคู่ค้ารายนี้แล้ว จึงเปลี่ยนคู่ค้าไม่ได้")
	return f.Err()
}

func (s *Service) SubmitOrder(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		o, err := lockOrder(ctx, tx, id, version, "DRAFT", "RETURNED")
		if err != nil {
			return err
		}
		return s.submitOrder(ctx, tx, u, o)
	})
	if err != nil {
		return err
	}
	return s.respondOrder(w, r, http.StatusOK, id)
}

func (s *Service) submitOrder(ctx context.Context, tx pgx.Tx, u *auth.User, o *lockedOrder) error {
	if err := checkOrderBudget(ctx, tx, o); err != nil {
		return err
	}
	tags := []string{}
	if o.Revision > 0 {
		tags = append(tags, tagAmended)
	}
	if slices.ContainsFunc(o.Lines, func(l orderLine) bool { return l.Qty.GreaterThan(l.PRQty) }) {
		tags = append(tags, tagOverPR)
	}
	var cheaper bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM procurement.quotations WHERE po_id = $1 AND total_amount < $2)`, o.ID, o.Total).Scan(&cheaper); err != nil {
		return err
	}
	if cheaper {
		tags = append(tags, tagNotLowest)
	}

	// SRS 6.2 ข้อ 3: PO รวมยอดตามโครงการและคู่ค้า หรือคู่ค้าอย่างเดียวตามพารามิเตอร์ ล็อกคู่ค้าไว้เพื่อให้ PO ที่ส่งพร้อมกันเห็นกัน
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('po-split:' || $1::text))`, o.VendorID); err != nil {
		return err
	}
	var others decimal.Decimal
	if err := tx.QueryRow(ctx, `
		SELECT coalesce(sum(total_amount), 0) FROM procurement.purchase_orders
		WHERE vendor_id = $2 AND id <> $1
		  AND (project_id IS NOT DISTINCT FROM $3 OR (SELECT value #>> '{}' FROM core.system_control_parameters WHERE key = 'anti_split_po_match') = 'VENDOR')
		  AND status NOT IN ('DRAFT','RETURNED','REJECTED','VOIDED','CANCELLED') AND submitted_at > `+approval.SplitWindow,
		o.ID, o.VendorID, o.ProjectID).Scan(&others); err != nil {
		return err
	}
	routed, split, err := approval.SplitRoute(ctx, tx, o.docType(), o.variant(), o.Total, others)
	if err != nil {
		return err
	}
	if split {
		tags = append(tags, tagSplit)
		if err := approval.LogSplit(ctx, tx, o.docType(), o.ID, o.DocNo, o.ProjectID, o.Total, routed, u.ID); err != nil {
			return err
		}
	}
	var vendor string
	if err := tx.QueryRow(ctx, `
		UPDATE procurement.purchase_orders o SET status = 'PENDING_APPROVAL', submitted_at = now(), split_flagged = $2, version = o.version + 1
		FROM procurement.vendors v WHERE o.id = $1 AND v.id = o.vendor_id RETURNING v.name`, o.ID, split).Scan(&vendor); err != nil {
		return err
	}
	return s.approvals.Submit(ctx, tx, approval.Submission{
		DocType: o.docType(), DocID: o.ID, DocNo: o.DocNo, Title: "สั่งซื้อจาก " + vendor + " ตาม " + o.PRDocNo, Variant: o.variant(), ProjectID: o.ProjectID,
		Amount: o.Total, RoutedAmount: routed, Tags: tags, CreatedBy: u.ID,
	})
}

// checkOrderBudget กันไม่ให้ PO เกินงบ ยกเว้นใบขอซื้อที่อนุมัติแบบเกินงบตาม TOA #1H-3 หรือ #2 แล้ว และยอด PO รวมไม่เกินยอดที่อนุมัติไว้
func checkOrderBudget(ctx context.Context, tx pgx.Tx, o *lockedOrder) error {
	var remaining, required decimal.Decimal
	if o.ProjectID == nil {
		var budget uuid.UUID
		var consumed decimal.Decimal
		if err := tx.QueryRow(ctx, `SELECT hq_budget_id, budget_consumed FROM procurement.purchase_requisitions WHERE id = $1`, o.PRID).Scan(&budget, &consumed); err != nil {
			return err
		}
		after, err := hqConsumption(ctx, tx, o.PRID, o.ID)
		if err != nil {
			return err
		}
		if remaining, err = cost.LockHQRemaining(ctx, tx, budget); err != nil {
			return err
		}
		required = after.Sub(consumed)
	} else {
		b, err := cost.Lock(ctx, tx, *o.ProjectID, *o.WBSID)
		if err != nil {
			return err
		}
		remaining, required = b.Remaining(), o.outstanding().Sub(o.Committed)
	}
	if required.Sign() <= 0 || required.LessThanOrEqual(remaining) {
		return nil
	}
	if o.PROverBudget {
		var total decimal.Decimal
		if err := tx.QueryRow(ctx, `
			SELECT coalesce(sum(o.total_amount), 0) FROM procurement.purchase_orders o WHERE o.pr_id = $1 AND (o.id = $2 OR `+effectiveOrder+`)`, o.PRID, o.ID).Scan(&total); err != nil {
			return err
		}
		if total.LessThanOrEqual(o.PRTotal) {
			return nil
		}
	}
	return cost.ErrOverBudget
}

type orderSnapshot struct {
	VendorID           uuid.UUID       `json:"vendorId"`
	PaymentTerms       string          `json:"paymentTerms"`
	DeliveryDate       string          `json:"deliveryDate"`
	SingleSource       bool            `json:"singleSource"`
	SingleSourceReason *string         `json:"singleSourceReason"`
	Total              decimal.Decimal `json:"total"`
	VAT                decimal.Decimal `json:"vat"`
	Status             string          `json:"status"`
	Lines              []orderLine     `json:"lines"`
	Quotations         []Quotation     `json:"quotations"`
}

// AmendOrder เก็บฉบับที่อนุมัติแล้ว บันทึกเงื่อนไขใหม่ และเริ่มรอบอนุมัติใหม่ทั้งหมด (TC-PO-009)
// ระหว่างรออนุมัติรับของไม่ได้ ถ้าไม่อนุมัติ PO กลับไปใช้ฉบับเดิม
func (s *Service) AmendOrder(w http.ResponseWriter, r *http.Request) error {
	return s.changeOrder(w, r, func(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, in OrderInput) error {
		f := valid.Fields{}
		f.Text(&in.Reason, "reason", "โปรดระบุเหตุผลที่แก้ไข")
		if err := f.Err(); err != nil {
			return err
		}
		o, err := lockOrder(ctx, tx, id, in.Version, "APPROVED", "PARTIALLY_RECEIVED")
		if err != nil {
			return err
		}
		if err := o.checkFixed(in); err != nil {
			return err
		}
		snap := orderSnapshot{VendorID: o.VendorID, SingleSource: o.SingleSource, Total: o.Total, Status: o.Status, Lines: o.Lines}
		if err := tx.QueryRow(ctx, `SELECT payment_terms, delivery_date::text, single_source_reason, vat_amount FROM procurement.purchase_orders WHERE id = $1`, id).
			Scan(&snap.PaymentTerms, &snap.DeliveryDate, &snap.SingleSourceReason, &snap.VAT); err != nil {
			return err
		}
		if snap.Quotations, err = db.List[Quotation](ctx, tx, `SELECT vendor_id, total_amount, valid_until::text FROM procurement.quotations WHERE po_id = $1`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO procurement.po_revisions (po_id, revision, snapshot, reason, created_by) VALUES ($1, $2, $3, $4, $5)`,
			id, o.Revision, snap, in.Reason, u.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE procurement.purchase_orders SET revision = revision + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		if err := s.saveOrder(ctx, tx, u, id, in, true); err != nil {
			return err
		}
		if err := audit.Write(ctx, tx, u.ID, "AMEND", docPO, id.String(), map[string]any{"doc_no": o.DocNo, "reason": in.Reason, "from_total": o.Total}); err != nil {
			return err
		}
		if o, err = loadOrder(ctx, tx, id, true); err != nil {
			return err
		}
		return s.submitOrder(ctx, tx, u, o)
	})
}

// restoreOrder คืน PO เป็นฉบับที่อนุมัติล่าสุด ไม่มีการรับของระหว่างแก้ไข จำนวนที่รับแล้วจึงไม่เปลี่ยน
func restoreOrder(ctx context.Context, tx pgx.Tx, o *lockedOrder) error {
	var raw []byte
	if err := tx.QueryRow(ctx, `SELECT snapshot FROM procurement.po_revisions WHERE po_id = $1 AND revision = $2`, o.ID, o.Revision-1).Scan(&raw); err != nil {
		return err
	}
	var snap orderSnapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE procurement.purchase_orders SET vendor_id = $2, payment_terms = $3, delivery_date = $4, is_single_source = $5, single_source_reason = $6,
		  total_amount = $7, vat_amount = $8, status = $9, version = version + 1 WHERE id = $1`,
		o.ID, snap.VendorID, snap.PaymentTerms, snap.DeliveryDate, snap.SingleSource, snap.SingleSourceReason, snap.Total, snap.VAT, snap.Status); err != nil {
		return err
	}
	keep := []uuid.UUID{}
	for _, l := range snap.Lines {
		keep = append(keep, l.PRLineID)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM procurement.po_lines WHERE po_id = $1 AND pr_line_id <> ALL ($2)`, o.ID, keep); err != nil {
		return err
	}
	for _, l := range snap.Lines {
		if _, err := tx.Exec(ctx, `
			INSERT INTO procurement.po_lines (id, po_id, line_no, pr_line_id, item_id, wbs_id, qty, unit_price, amount) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
			ON CONFLICT (po_id, pr_line_id) DO UPDATE SET qty = excluded.qty, unit_price = excluded.unit_price, amount = excluded.amount`,
			l.ID, o.ID, l.LineNo, l.PRLineID, l.ItemID, o.WBSID, l.Qty, l.Price, l.Amount); err != nil {
			return err
		}
	}
	return saveQuotations(ctx, tx, o.ID, snap.Quotations)
}

func (s *Service) onOrderDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, actor uuid.UUID) error {
	o, err := loadOrder(ctx, tx, id, true)
	if err != nil {
		return err
	}
	switch {
	case outcome == approval.Rejected && o.Revision > 0:
		if err := restoreOrder(ctx, tx, o); err != nil {
			return err
		}
	case outcome != approval.Approved:
		if _, err := tx.Exec(ctx, `UPDATE procurement.purchase_orders SET status = $2, version = version + 1 WHERE id = $1`, id, outcome); err != nil {
			return err
		}
	default:
		// ตรวจงบซ้ำ เพราะเอกสารอื่นอาจใช้งบไปแล้วระหว่างรออนุมัติ (SDS หมวด 8 ข้อ 3)
		if err := checkOrderBudget(ctx, tx, o); err != nil {
			return err
		}
		if err := setOrderStatus(ctx, tx, o); err != nil {
			return err
		}
		if err := commitOrder(ctx, tx, o, fmt.Sprintf("COMMIT:%d", o.Revision), o.outstanding(), actor); err != nil {
			return err
		}
	}
	return refreshRequisition(ctx, tx, o.PRID)
}

// setOrderStatus ตั้งสถานะของ PO ที่อนุมัติแล้วจากจำนวนที่รับ
func setOrderStatus(ctx context.Context, tx pgx.Tx, o *lockedOrder) error {
	_, err := tx.Exec(ctx, `
		UPDATE procurement.purchase_orders SET version = version + 1, status = CASE
		  WHEN $2 THEN 'CLOSED'
		  WHEN EXISTS (SELECT 1 FROM procurement.goods_receipts WHERE po_id = $1) THEN 'PARTIALLY_RECEIVED'
		  ELSE 'APPROVED' END WHERE id = $1`, o.ID, o.fullyReceived())
	return err
}

// commitOrder ปรับยอด Committed ของ PO ให้เท่ากับ target PO เข้าคลัง HQ ใช้งบคลังกลางแทนจึงไม่มี Committed
func commitOrder(ctx context.Context, tx pgx.Tx, o *lockedOrder, event string, target decimal.Decimal, actor uuid.UUID) error {
	if o.ProjectID == nil {
		return nil
	}
	today := db.Today()
	if _, err := cost.Post(ctx, tx, cost.Entry{ProjectID: *o.ProjectID, WBSID: *o.WBSID, Event: event, SourceType: docPO, SourceID: o.ID,
		Committed: target.Sub(o.Committed), DocumentDate: today, PostingDate: today, By: actor}); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE procurement.purchase_orders SET committed_amount = $2 WHERE id = $1`, o.ID, target)
	return err
}

// refreshRequisition ปรับสถานะใบขอซื้อตามจำนวนที่ออก PO แล้ว และปรับยอดใช้งบคลังกลาง
func refreshRequisition(ctx context.Context, tx pgx.Tx, prID uuid.UUID) error {
	if _, err := tx.Exec(ctx, `
		UPDATE procurement.purchase_requisitions r SET version = r.version + 1, status = n.status
		FROM (SELECT CASE WHEN bool_and(coalesce(p.qty, 0) >= l.qty) THEN 'ORDERED' ELSE 'APPROVED' END AS status
		      FROM procurement.pr_lines l LEFT JOIN (
		        SELECT x.pr_line_id, sum(x.qty) AS qty FROM procurement.po_lines x JOIN procurement.purchase_orders o ON o.id = x.po_id
		        WHERE o.pr_id = $1 AND `+effectiveOrder+` GROUP BY 1) p ON p.pr_line_id = l.id WHERE l.pr_id = $1) n
		WHERE r.id = $1 AND r.status IN ('APPROVED','ORDERED') AND r.status <> n.status`, prID); err != nil {
		return err
	}
	return syncHQBudget(ctx, tx, prID)
}

type closeInput struct {
	Version int    `json:"version"`
	Reason  string `json:"reason"`
}

func (s *Service) closeOrder(w http.ResponseWriter, r *http.Request, needsReason bool, act func(context.Context, pgx.Tx, *auth.User, uuid.UUID, closeInput) error) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in closeInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if needsReason {
		f := valid.Fields{}
		f.Text(&in.Reason, "reason", "โปรดระบุเหตุผล")
		if err := f.Err(); err != nil {
			return err
		}
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error { return act(ctx, tx, u, id, in) }); err != nil {
		return err
	}
	return s.respondOrder(w, r, http.StatusOK, id)
}

// CancelOrder ยกเลิกฉบับร่าง หรือถอนการแก้ไขที่ถูกส่งกลับแล้วกลับไปใช้ฉบับที่อนุมัติล่าสุด
func (s *Service) CancelOrder(w http.ResponseWriter, r *http.Request) error {
	return s.closeOrder(w, r, false, func(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, in closeInput) error {
		o, err := lockOrder(ctx, tx, id, in.Version, "DRAFT", "RETURNED")
		if err != nil {
			return err
		}
		action := "CANCEL"
		if o.Revision > 0 {
			action = "WITHDRAW_AMENDMENT"
			err = restoreOrder(ctx, tx, o)
		} else {
			_, err = tx.Exec(ctx, `UPDATE procurement.purchase_orders SET status = 'CANCELLED', version = version + 1 WHERE id = $1`, id)
		}
		if err != nil {
			return err
		}
		if err := refreshRequisition(ctx, tx, o.PRID); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, action, docPO, id.String(), map[string]any{"doc_no": o.DocNo})
	})
}

// VoidOrder ยกเลิก PO ที่อนุมัติแล้วและยังไม่เคยรับของ ใบขอซื้อกลับมาออก PO ใหม่ได้ (TC-PO-010)
func (s *Service) VoidOrder(w http.ResponseWriter, r *http.Request) error {
	return s.closeOrder(w, r, true, func(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, in closeInput) error {
		return endOrder(ctx, tx, u, id, in, "VOIDED")
	})
}

// ShortCloseOrder ปิดยอดส่วนที่ยังไม่ได้รับและคืน Committed ใบขอซื้อส่วนนั้นถือว่าจบ ถ้ายังต้องการของให้เปิดใบขอซื้อใหม่
func (s *Service) ShortCloseOrder(w http.ResponseWriter, r *http.Request) error {
	return s.closeOrder(w, r, true, func(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, in closeInput) error {
		return endOrder(ctx, tx, u, id, in, "SHORT_CLOSED")
	})
}

func endOrder(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, in closeInput, status string) error {
	o, err := lockOrder(ctx, tx, id, in.Version, "APPROVED", "PARTIALLY_RECEIVED")
	if err != nil {
		return err
	}
	if status == "VOIDED" && o.Status != "APPROVED" {
		return errVoidReceived
	}
	if status == "SHORT_CLOSED" && o.Status != "PARTIALLY_RECEIVED" {
		return httpx.NewError(http.StatusConflict, "PO_NOT_RECEIVED", "PO นี้ยังไม่มีการรับของ โปรดใช้คำสั่งยกเลิก (Void) แทน")
	}
	if _, err := tx.Exec(ctx, `UPDATE procurement.purchase_orders SET status = $2, close_reason = $3, version = version + 1 WHERE id = $1`, id, status, in.Reason); err != nil {
		return err
	}
	if err := commitOrder(ctx, tx, o, status, decimal.Zero, u.ID); err != nil {
		return err
	}
	if err := refreshRequisition(ctx, tx, o.PRID); err != nil {
		return err
	}
	return audit.Write(ctx, tx, u.ID, status, docPO, id.String(), map[string]any{"doc_no": o.DocNo, "reason": in.Reason, "released": o.Committed})
}
