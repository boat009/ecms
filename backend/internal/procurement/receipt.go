package procurement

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

	"ecms/backend/internal/auth"
	"ecms/backend/internal/cost"
	"ecms/backend/internal/finance"
	"ecms/backend/internal/inventory"
	"ecms/backend/internal/platform/attach"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/notify"
	"ecms/backend/internal/platform/valid"
)

const docGR = "GR"

type ReceiptLineInput struct {
	POLineID uuid.UUID       `json:"poLineId"`
	Qty      decimal.Decimal `json:"qty"`
}

// ReceiptInput ใช้ทั้งการรับของและการคืนผู้ขาย
// Offline คือฉบับร่างที่บันทึกบนมือถือแล้วส่งภายหลัง ส่วนที่เกิน PO จะเข้าคิวให้ PM ตรวจแทนการปฏิเสธทั้งใบ (NFR-1.2)
type ReceiptInput struct {
	ID               *uuid.UUID         `json:"id"`
	POID             uuid.UUID          `json:"poId"`
	Kind             string             `json:"kind"`
	DeliveryNoteNo   string             `json:"deliveryNoteNo"`
	DocumentDate     string             `json:"documentDate"`
	Note             string             `json:"note"`
	SubstituteReason string             `json:"substituteReason"`
	Offline          bool               `json:"offline"`
	Capture          *attach.Capture    `json:"capture"`
	Lines            []ReceiptLineInput `json:"lines"`
}

func (in *ReceiptInput) validate() error {
	f := valid.Fields{}
	isReturn := in.Kind == "VENDOR_RETURN"
	f.Check(isReturn || in.Kind == "RECEIPT", "kind", "ประเภทไม่ถูกต้อง")
	if isReturn {
		f.Text(&in.DeliveryNoteNo, "deliveryNoteNo", "โปรดระบุเลขที่ใบคืนของ")
		f.Text(&in.Note, "note", "โปรดระบุเหตุผลที่คืน")
		f.Check(!in.Offline, "offline", "คืนของต้องทำขณะออนไลน์")
	} else {
		f.Text(&in.DeliveryNoteNo, "deliveryNoteNo", "โปรดระบุเลขที่ใบส่งของ")
		in.Note = strings.TrimSpace(in.Note)
		f.Check(len([]rune(in.Note)) <= 500, "note", "ข้อความยาวเกิน 500 ตัวอักษร")
	}
	f.Check(valid.Date(in.DocumentDate) && in.DocumentDate <= db.Today(), "documentDate", "ต้องเป็นวันที่ไม่เกินวันนี้")
	f.Check(!in.Offline || in.ID != nil && *in.ID != uuid.Nil && in.Capture != nil, "id", "ฉบับออฟไลน์ต้องมี id และเวลาที่บันทึก")
	if in.Capture != nil {
		in.Capture.Check(f, time.Now())
	}
	f.Check(len(in.Lines) > 0, "lines", "ต้องมีอย่างน้อย 1 รายการ")
	seen := map[uuid.UUID]bool{}
	for i, l := range in.Lines {
		field := fmt.Sprintf("lines.%d.qty", i)
		f.Check(l.Qty.Sign() > 0 && valid.Decimal(l.Qty, 4), field, "จำนวนต้องมากกว่า 0 และมีทศนิยมไม่เกิน 4 ตำแหน่ง")
		f.Check(!seen[l.POLineID], field, "มีรายการนี้แล้ว")
		seen[l.POLineID] = true
	}
	return f.Err()
}

// ---- อ่านข้อมูล

type ReceiptSummary struct {
	ID             uuid.UUID `json:"id"`
	DocNo          string    `json:"docNo"`
	Kind           string    `json:"kind"`
	POID           uuid.UUID `json:"poId"`
	PODocNo        string    `json:"poDocNo"`
	VendorName     string    `json:"vendorName"`
	WarehouseName  string    `json:"warehouseName"`
	DeliveryNoteNo string    `json:"deliveryNoteNo"`
	DocumentDate   string    `json:"documentDate"`
	PostingDate    string    `json:"postingDate"`
	Status         string    `json:"status"`
	ReceivedBy     string    `json:"receivedBy"`
	Substitute     bool      `json:"substitute"`
	CreatedAt      time.Time `json:"createdAt"`
}

const receiptSummarySQL = `
	SELECT g.id, coalesce(g.doc_no, ''), g.kind, o.id, o.doc_no, v.name, w.name, g.delivery_note_no, g.document_date::text, coalesce(g.posting_date::text, ''), g.status, u.display_name,
	  g.substitute_reason IS NOT NULL, g.created_at
	FROM procurement.goods_receipts g JOIN procurement.purchase_orders o ON o.id = g.po_id JOIN procurement.vendors v ON v.id = o.vendor_id
	JOIN inventory.warehouses w ON w.id = g.warehouse_id JOIN iam.users u ON u.id = g.received_by`

func (s *Service) ListReceipts(w http.ResponseWriter, r *http.Request) error {
	var out []ReceiptSummary
	err := s.db.InTx(r.Context(), auth.Current(r.Context()).Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[ReceiptSummary](r.Context(), tx, receiptSummarySQL+` ORDER BY g.created_at DESC, g.id LIMIT 300`)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

type ReceiptLine struct {
	POLineID uuid.UUID        `json:"poLineId"`
	ItemCode string           `json:"itemCode"`
	ItemName string           `json:"itemName"`
	Unit     string           `json:"unit"`
	Qty      decimal.Decimal  `json:"qty"`
	Value    *decimal.Decimal `json:"value"`
}

type ReceiptException struct {
	ID         uuid.UUID       `json:"id"`
	ItemCode   string          `json:"itemCode"`
	ItemName   string          `json:"itemName"`
	Unit       string          `json:"unit"`
	ExcessQty  decimal.Decimal `json:"excessQty"`
	Resolution *string         `json:"resolution"`
	ResolvedBy *string         `json:"resolvedBy"`
	ResolvedAt *time.Time      `json:"resolvedAt"`
}

type GoodsReceipt struct {
	ReceiptSummary
	Note             string             `json:"note"`
	SubstituteReason *string            `json:"substituteReason"`
	DeviceCapturedAt *time.Time         `json:"deviceCapturedAt"`
	DelayedSync      bool               `json:"delayedSync"`
	ClockSuspect     bool               `json:"clockSuspect"`
	Lines            []ReceiptLine      `json:"lines"`
	Exceptions       []ReceiptException `json:"exceptions"`
	Photos           []ReceiptPhoto     `json:"photos"`
	CanResolve       bool               `json:"canResolve"`
}

func (s *Service) GetReceipt(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondReceipt(w, r, http.StatusOK, id)
}

func (s *Service) respondReceipt(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var g GoodsReceipt
	var project *uuid.UUID
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		list, err := db.List[ReceiptSummary](ctx, tx, receiptSummarySQL+` WHERE g.id = $1`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return httpx.ErrNotFound
		}
		g.ReceiptSummary = list[0]
		if err := tx.QueryRow(ctx, `SELECT note, substitute_reason, device_captured_at, delayed_sync, clock_suspect, project_id FROM procurement.goods_receipts WHERE id = $1`, id).
			Scan(&g.Note, &g.SubstituteReason, &g.DeviceCapturedAt, &g.DelayedSync, &g.ClockSuspect, &project); err != nil {
			return err
		}
		if g.Lines, err = db.List[ReceiptLine](ctx, tx, `
			SELECT p.id, i.code, i.name || ' ' || i.spec, i.unit, l.qty, l.value FROM procurement.gr_lines l JOIN procurement.po_lines p ON p.id = l.po_line_id
			JOIN inventory.items i ON i.id = p.item_id WHERE l.gr_id = $1 ORDER BY p.line_no`, id); err != nil {
			return err
		}
		g.Exceptions, err = db.List[ReceiptException](ctx, tx, `
			SELECT e.id, i.code, i.name || ' ' || i.spec, i.unit, e.excess_qty, e.resolution, u.display_name, e.resolved_at
			FROM procurement.gr_exceptions e JOIN procurement.po_lines p ON p.id = e.po_line_id JOIN inventory.items i ON i.id = p.item_id
			LEFT JOIN iam.users u ON u.id = e.resolved_by WHERE e.gr_id = $1 ORDER BY p.line_no`, id)
		if err != nil {
			return err
		}
		g.Photos, err = receiptPhotos(ctx, tx, id, u.ID, canResolve(u, project))
		return err
	})
	if err != nil {
		return err
	}
	g.CanResolve = g.Status == "EXCEPTION" && canResolve(u, project)
	if u.HidesCost {
		for i := range g.Lines {
			g.Lines[i].Value = nil
		}
	}
	return httpx.JSON(w, status, g)
}

type ReceivableLine struct {
	POLineID    uuid.UUID       `json:"poLineId"`
	ItemCode    string          `json:"itemCode"`
	ItemName    string          `json:"itemName"`
	Unit        string          `json:"unit"`
	Qty         decimal.Decimal `json:"qty"`
	ReceivedQty decimal.Decimal `json:"receivedQty"`
	MaxQty      decimal.Decimal `json:"maxQty"`
	Returnable  decimal.Decimal `json:"returnableQty"`
}

type Receivable struct {
	POID          uuid.UUID        `json:"poId"`
	DocNo         string           `json:"docNo"`
	VendorName    string           `json:"vendorName"`
	WarehouseName string           `json:"warehouseName"`
	ProjectCode   *string          `json:"projectCode"`
	DeliveryDate  string           `json:"deliveryDate"`
	Status        string           `json:"status"`
	Substitute    bool             `json:"substitute"`
	Blocked       bool             `json:"blocked"`
	Lines         []ReceivableLine `json:"lines"`
}

// maxReceivable คือจำนวนที่รับเพิ่มได้ รวมค่าที่ยอมให้เกินตามรหัสสินค้า
const maxReceivable = `greatest(trunc(l.qty * (1 + i.qty_tolerance_pct / 100), 4) - l.received_qty, 0)`

// ListReceivable คืน PO ที่ผู้ใช้ตรวจรับหรือคืนของได้ ไม่มีราคา (SRS 2.2) Blocked คือผู้ใช้เป็นผู้สร้างใบขอซื้อ (SOD-02)
func (s *Service) ListReceivable(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	statuses := []string{"APPROVED", "PARTIALLY_RECEIVED"}
	if r.URL.Query().Get("kind") == "VENDOR_RETURN" {
		statuses = []string{"PARTIALLY_RECEIVED", "CLOSED", "SHORT_CLOSED"}
	}
	out := []Receivable{}
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			SELECT o.id, o.doc_no, v.name, w.name, p.code, o.delivery_date::text, o.status, o.project_id, r.created_by,
			  l.id, i.code, i.name || ' ' || i.spec, i.unit, l.qty, l.received_qty, `+maxReceivable+`, l.received_qty
			FROM procurement.purchase_orders o JOIN procurement.purchase_requisitions r ON r.id = o.pr_id JOIN procurement.vendors v ON v.id = o.vendor_id
			JOIN inventory.warehouses w ON w.id = o.deliver_to LEFT JOIN project.projects p ON p.id = o.project_id
			JOIN procurement.po_lines l ON l.po_id = o.id JOIN inventory.items i ON i.id = l.item_id
			WHERE o.status = ANY ($1) ORDER BY o.delivery_date, o.id, l.line_no`, statuses)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var x Receivable
			var l ReceivableLine
			var project *uuid.UUID
			var requester uuid.UUID
			if err := rows.Scan(&x.POID, &x.DocNo, &x.VendorName, &x.WarehouseName, &x.ProjectCode, &x.DeliveryDate, &x.Status, &project, &requester,
				&l.POLineID, &l.ItemCode, &l.ItemName, &l.Unit, &l.Qty, &l.ReceivedQty, &l.MaxQty, &l.Returnable); err != nil {
				return err
			}
			allowed, substitute := inventory.Receiver(u, project)
			if !allowed {
				continue
			}
			if n := len(out); n == 0 || out[n-1].POID != x.POID {
				x.Substitute, x.Blocked = substitute, requester == u.ID
				out = append(out, x)
			}
			out[len(out)-1].Lines = append(out[len(out)-1].Lines, l)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// ---- รับของและคืนของ

func (s *Service) CreateReceipt(w http.ResponseWriter, r *http.Request) error {
	var in ReceiptInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var id uuid.UUID
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (uuid.UUID, error) { return s.receive(ctx, tx, u, in) })
		return err
	})
	if err != nil {
		return err
	}
	return s.respondReceipt(w, r, http.StatusCreated, id)
}

func (s *Service) receive(ctx context.Context, tx pgx.Tx, u *auth.User, in ReceiptInput) (uuid.UUID, error) {
	id := uuid.New()
	if in.ID != nil {
		// แอปมือถือสร้าง id เอง การ sync ซ้ำด้วย key ใหม่จึงได้ใบเดิม
		id = *in.ID
		var same bool
		err := tx.QueryRow(ctx, `SELECT received_by = $2 AND po_id = $3 FROM procurement.goods_receipts WHERE id = $1`, id, u.ID, in.POID).Scan(&same)
		if err == nil && same {
			return id, nil
		}
		if err == nil {
			return id, httpx.ErrConflict
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return id, err
		}
	}
	isReturn := in.Kind == "VENDOR_RETURN"
	o, err := loadOrder(ctx, tx, in.POID, true)
	if err != nil {
		return id, err
	}
	substitute, err := inventory.CheckReceiver(u, o.ProjectID, o.PRCreator, in.SubstituteReason)
	if err != nil {
		return id, err
	}
	statuses := []string{"APPROVED", "PARTIALLY_RECEIVED"}
	if isReturn {
		statuses = []string{"PARTIALLY_RECEIVED", "CLOSED", "SHORT_CLOSED"}
	} else if in.Offline {
		statuses = append(statuses, "CLOSED", "SHORT_CLOSED") // ของที่รับออฟไลน์หลัง PO ปิดไปแล้ว ต้องเข้าคิวตรวจ ไม่หายไป
	}
	if !slices.Contains(statuses, o.Status) {
		return id, httpx.NewError(http.StatusConflict, "PO_NOT_RECEIVABLE", "PO นี้อยู่ในสถานะที่รับหรือคืนของไม่ได้")
	}

	accepted, excess, err := matchLines(ctx, tx, o, in, isReturn)
	if err != nil {
		return id, err
	}
	posting, err := finance.PostingDate(ctx, tx, in.DocumentDate)
	if err != nil {
		return id, err
	}
	prefix, status := "GR", "POSTED"
	if isReturn {
		prefix = "GRR"
	}
	if len(excess) > 0 {
		status = "EXCEPTION"
	}
	docNo, err := db.NextDocNo(ctx, tx, prefix)
	if err != nil {
		return id, err
	}
	var reason *string
	if substitute {
		reason = &in.SubstituteReason
	}
	capture := attach.Capture{} // ว่างเมื่อรับของผ่านเว็บ
	if in.Capture != nil {
		capture = *in.Capture
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO procurement.goods_receipts (id, doc_no, kind, po_id, warehouse_id, project_id, delivery_note_no, document_date, posting_date, received_by, substitute_reason, status, note,
		  device_captured_at, monotonic_elapsed_ms, last_server_offset_ms, last_server_sync_at, delayed_sync, clock_suspect)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19)`,
		id, docNo, in.Kind, o.ID, o.WarehouseID, o.ProjectID, in.DeliveryNoteNo, in.DocumentDate, posting, u.ID, reason, status, in.Note,
		capture.DeviceCapturedAt, capture.MonotonicElapsedMS, capture.LastServerOffsetMS, capture.LastServerSyncAt, capture.DelayedSync, capture.Suspect); err != nil {
		return id, err
	}
	if err := postReceipt(ctx, tx, o, accepted, isReturn, inventory.Doc{Type: docGR, ID: id, DocumentDate: in.DocumentDate, PostingDate: posting, By: u.ID}); err != nil {
		return id, err
	}
	for line, qty := range excess {
		if _, err := tx.Exec(ctx, `INSERT INTO procurement.gr_exceptions (gr_id, po_line_id, excess_qty) VALUES ($1, $2, $3)`, id, line, qty); err != nil {
			return id, err
		}
	}
	if len(excess) > 0 {
		title, link := "รับของเกิน PO รอตรวจ "+docNo, "/goods-receipts/"+id.String()
		if o.ProjectID != nil {
			err = notify.ProjectPM(ctx, tx, *o.ProjectID, "GR_EXCEPTION", title, link)
		} else {
			err = notify.Role(ctx, tx, "WAREHOUSE_MANAGER", "GR_EXCEPTION", title, link)
		}
		if err != nil {
			return id, err
		}
	}
	if substitute {
		if err := inventory.LogSubstitute(ctx, tx, docGR, id, docNo, o.ProjectID, in.SubstituteReason, u.ID); err != nil {
			return id, err
		}
	}
	return id, audit.Write(ctx, tx, u.ID, in.Kind, docGR, id.String(), map[string]any{"doc_no": docNo, "po": o.DocNo, "lines": in.Lines, "delivery_note_no": in.DeliveryNoteNo})
}

type acceptedLine struct {
	*orderLine
	qty decimal.Decimal
}

// matchLines เทียบจำนวนกับ PO ออนไลน์ปฏิเสธส่วนเกิน ออฟไลน์แยกส่วนเกินเข้าคิวตรวจ
func matchLines(ctx context.Context, tx pgx.Tx, o *lockedOrder, in ReceiptInput, isReturn bool) (accepted []acceptedLine, excess map[uuid.UUID]decimal.Decimal, err error) {
	type limit struct {
		ID  uuid.UUID
		Max decimal.Decimal
	}
	rows, err := db.List[limit](ctx, tx, `SELECT l.id, `+maxReceivable+` FROM procurement.po_lines l JOIN inventory.items i ON i.id = l.item_id WHERE l.po_id = $1`, o.ID)
	if err != nil {
		return nil, nil, err
	}
	limits := map[uuid.UUID]decimal.Decimal{}
	for _, l := range rows {
		limits[l.ID] = l.Max
	}
	closed := !isReturn && (o.Status == "CLOSED" || o.Status == "SHORT_CLOSED")
	excess = map[uuid.UUID]decimal.Decimal{}
	f := valid.Fields{}
	for i, l := range in.Lines {
		field := fmt.Sprintf("lines.%d.qty", i)
		at := slices.IndexFunc(o.Lines, func(x orderLine) bool { return x.ID == l.POLineID })
		if at < 0 {
			f.Check(false, field, "ไม่พบรายการนี้ใน PO")
			continue
		}
		line := &o.Lines[at]
		most := limits[line.ID]
		if isReturn {
			f.Check(l.Qty.LessThanOrEqual(line.Received), field, "คืนได้ไม่เกินที่รับไว้ "+line.Received.String())
			most = line.Received
		}
		if closed {
			most = decimal.Zero
		}
		if l.Qty.GreaterThan(most) {
			f.Check(in.Offline, field, "รับเพิ่มได้ไม่เกิน "+most.String())
			excess[line.ID] = l.Qty.Sub(most)
			l.Qty = most
		}
		if l.Qty.Sign() > 0 {
			accepted = append(accepted, acceptedLine{line, l.Qty})
		}
	}
	return accepted, excess, f.Err()
}

// postReceipt ปรับจำนวนใน PO งบ และสต็อกพร้อมกัน
// รับของ: ปล่อย Committed ตามราคา PO แล้วบันทึก Uninstalled คืนของ: กลับรายการ โดยมูลค่าที่ออกจากคลังใช้ต้นทุนเฉลี่ย
func postReceipt(ctx context.Context, tx pgx.Tx, o *lockedOrder, lines []acceptedLine, isReturn bool, doc inventory.Doc) error {
	keys := make([]inventory.Key, len(lines))
	for i, l := range lines {
		keys[i] = inventory.Key{WarehouseID: o.WarehouseID, ItemID: l.ItemID, WBSID: o.WBSID}
	}
	if o.ProjectID != nil {
		if _, err := cost.Lock(ctx, tx, *o.ProjectID, *o.WBSID); err != nil {
			return err
		}
	}
	if err := inventory.Lock(ctx, tx, keys...); err != nil {
		return err
	}
	moved := decimal.Zero
	for i, l := range lines {
		var value decimal.Decimal
		signed := l.qty
		if isReturn {
			var err error
			value, err = inventory.Take(ctx, tx, keys[i], "VENDOR_RETURN", l.qty, doc)
			if errors.Is(err, inventory.ErrInsufficientStock) {
				return httpx.NewError(http.StatusConflict, "INSUFFICIENT_STOCK", "ของในคลังเหลือไม่พอให้คืน เพราะถูกเบิกหรือจองไปแล้ว")
			}
			if err != nil {
				return err
			}
			signed = l.qty.Neg()
			moved = moved.Sub(value)
		} else {
			value = l.Price.Mul(l.qty).Round(2)
			if err := inventory.Receive(ctx, tx, keys[i], "PO_RECEIPT", l.qty, value, doc); err != nil {
				return err
			}
			moved = moved.Add(value)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO procurement.gr_lines (gr_id, po_line_id, qty, unit_cost, value) VALUES ($1, $2, $3, $4, $5)`,
			doc.ID, l.ID, l.qty, value.Div(l.qty).Round(6), value); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE procurement.po_lines SET received_qty = received_qty + $2 WHERE id = $1`, l.ID, signed); err != nil {
			return err
		}
		l.Received = l.Received.Add(signed)
	}

	closed := o.Status == "SHORT_CLOSED"
	if !closed && len(lines) > 0 {
		if err := setOrderStatus(ctx, tx, o); err != nil {
			return err
		}
	}
	if o.ProjectID == nil {
		return nil
	}
	target := o.Committed
	if !closed {
		target = o.outstanding()
	}
	if _, err := cost.Post(ctx, tx, cost.Entry{ProjectID: *o.ProjectID, WBSID: *o.WBSID, Event: "RECEIPT", SourceType: docGR, SourceID: doc.ID,
		Committed: target.Sub(o.Committed), Uninstalled: moved, DocumentDate: doc.DocumentDate, PostingDate: doc.PostingDate, By: doc.By}); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `UPDATE procurement.purchase_orders SET committed_amount = $2 WHERE id = $1`, o.ID, target)
	return err
}

func canResolve(u *auth.User, project *uuid.UUID) bool {
	if project == nil {
		return u.HasRole("WAREHOUSE_MANAGER")
	}
	return u.HasRole("PM") && u.Scope.Includes(*project)
}

// ResolveException บันทึกผลตรวจส่วนที่รับเกิน: ส่งคืนผู้ขาย หรือให้จัดซื้อแก้ PO แล้วรับส่วนนั้นเป็นใบรับของใบใหม่
func (s *Service) ResolveException(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	exception, err := httpx.PathID(r, "exceptionId")
	if err != nil {
		return err
	}
	var in struct {
		Resolution string `json:"resolution"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if in.Resolution != "RETURN_TO_VENDOR" && in.Resolution != "AMEND_PO" {
		return httpx.Invalid(map[string]string{"resolution": "เลือกส่งคืนผู้ขายหรือแก้ PO"})
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		var project *uuid.UUID
		var docNo, status string
		var po, buyer uuid.UUID
		err := tx.QueryRow(ctx, `
			SELECT g.project_id, g.doc_no, g.status, o.id, o.created_by FROM procurement.goods_receipts g JOIN procurement.purchase_orders o ON o.id = g.po_id WHERE g.id = $1 FOR UPDATE OF g`, id).
			Scan(&project, &docNo, &status, &po, &buyer)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		}
		if err != nil {
			return err
		}
		if !canResolve(u, project) {
			return httpx.ErrForbidden
		}
		tag, err := tx.Exec(ctx, `
			UPDATE procurement.gr_exceptions SET resolution = $3, resolved_by = $4, resolved_at = now() WHERE id = $2 AND gr_id = $1 AND resolution IS NULL`, id, exception, in.Resolution, u.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.ErrConflict
		}
		if _, err := tx.Exec(ctx, `
			UPDATE procurement.goods_receipts SET status = 'POSTED' WHERE id = $1 AND NOT EXISTS (SELECT 1 FROM procurement.gr_exceptions WHERE gr_id = $1 AND resolution IS NULL)`, id); err != nil {
			return err
		}
		title := "ของที่รับเกินใน " + docNo + " ให้ส่งคืนผู้ขาย"
		if in.Resolution == "AMEND_PO" {
			title = "โปรดแก้ PO ให้ครอบคลุมของที่รับเกินใน " + docNo
		}
		if err := notify.User(ctx, tx, buyer, "GR_EXCEPTION_RESOLVED", title, "/purchase-orders/"+po.String()); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "RESOLVE_EXCEPTION", docGR, id.String(), map[string]any{"doc_no": docNo, "exception_id": exception, "resolution": in.Resolution})
	})
	if err != nil {
		return err
	}
	return s.respondReceipt(w, r, http.StatusOK, id)
}
