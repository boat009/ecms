package inventory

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
	"ecms/backend/internal/cost"
	"ecms/backend/internal/finance"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/valid"
)

const (
	docWriteOff  = "WRITE_OFF"
	docWriteDown = "WRITE_DOWN"

	writeOffSite  = "WRITE_OFF_SITE"
	writeOffHQ    = "WRITE_OFF_HQ"
	writeDown     = "WRITE_DOWN"
	writeReversal = "WRITE_DOWN_REVERSAL"
)

// AdjustmentInput คือใบตัดของสูญหาย (Kind WRITE_OFF) หรือใบตั้งและกลับค่าเผื่อ (WRITE_DOWN, WRITE_DOWN_REVERSAL)
// DiscrepancyID ใช้ตัดของขาดระหว่างส่ง คลัง สินค้า จำนวน และมูลค่ามาจากรายการของขาด
type AdjustmentInput struct {
	Kind          string          `json:"kind"`
	WarehouseID   uuid.UUID       `json:"warehouseId"`
	ItemID        uuid.UUID       `json:"itemId"`
	WBSID         *uuid.UUID      `json:"wbsId"`
	Qty           decimal.Decimal `json:"qty"`
	Amount        decimal.Decimal `json:"amount"`
	CountID       *uuid.UUID      `json:"countId"`
	DiscrepancyID *uuid.UUID      `json:"discrepancyId"`
	Reason        string          `json:"reason"`
	DocumentDate  string          `json:"documentDate"`
	Version       int             `json:"version"`
}

func (in *AdjustmentInput) validate() error {
	f := valid.Fields{}
	f.Check(slices.Contains([]string{docWriteOff, writeDown, writeReversal}, in.Kind), "kind", "ประเภทไม่ถูกต้อง")
	f.Check(in.DiscrepancyID == nil || in.Kind == docWriteOff, "kind", "ของขาดระหว่างส่งใช้ได้กับใบตัดสูญหายเท่านั้น")
	f.Text(&in.Reason, "reason", "โปรดระบุเหตุผล")
	f.Check(valid.Date(in.DocumentDate) && in.DocumentDate <= db.Today(), "documentDate", "ต้องเป็นวันที่ไม่เกินวันนี้")
	switch {
	case in.DiscrepancyID != nil:
	case in.Kind == docWriteOff:
		f.Check(in.Qty.Sign() > 0 && valid.Decimal(in.Qty, 4), "qty", "จำนวนต้องมากกว่า 0 และมีทศนิยมไม่เกิน 4 ตำแหน่ง")
	default:
		f.Check(in.Amount.Sign() > 0 && valid.Decimal(in.Amount, 2), "amount", "จำนวนเงินต้องมากกว่า 0 และมีทศนิยมไม่เกิน 2 ตำแหน่ง")
		in.Qty, in.WBSID = decimal.Zero, nil
	}
	return f.Err()
}

type AdjustmentSummary struct {
	ID            uuid.UUID        `json:"id"`
	DocNo         string           `json:"docNo"`
	Kind          string           `json:"kind"`
	WarehouseID   uuid.UUID        `json:"warehouseId"`
	WarehouseName string           `json:"warehouseName"`
	ItemID        uuid.UUID        `json:"itemId"`
	ItemCode      string           `json:"itemCode"`
	ItemName      string           `json:"itemName"`
	Unit          string           `json:"unit"`
	WBSID         *uuid.UUID       `json:"wbsId"`
	WBSCode       *string          `json:"wbsCode"`
	Qty           decimal.Decimal  `json:"qty"`
	Amount        *decimal.Decimal `json:"amount"`
	CountID       *uuid.UUID       `json:"countId"`
	CountDocNo    *string          `json:"countDocNo"`
	DiscrepancyID *uuid.UUID       `json:"discrepancyId"`
	TransferDocNo *string          `json:"transferDocNo"`
	Reason        string           `json:"reason"`
	DocumentDate  string           `json:"documentDate"`
	PostingDate   *string          `json:"postingDate"`
	Status        string           `json:"status"`
	CreatedBy     string           `json:"createdBy"`
	CreatedAt     time.Time        `json:"createdAt"`
	Version       int              `json:"version"`
	CreatorID     uuid.UUID        `json:"-"`
}

type Adjustment struct {
	AdjustmentSummary
	CanEdit bool                `json:"canEdit"`
	Route   *approval.RouteView `json:"route"`
}

const adjustmentSQL = `
	SELECT a.id, a.doc_no, a.kind, w.id, w.name || coalesce(' ' || p.name, ''), i.id, i.code, i.name || ' ' || i.spec, i.unit, c.id, c.code, a.qty, a.amount, a.count_id, n.doc_no, d.id, t.doc_no,
	  a.reason, a.document_date::text, a.posting_date::text, a.status, u.display_name, a.created_at, a.version, a.created_by
	FROM inventory.stock_adjustments a JOIN inventory.warehouses w ON w.id = a.warehouse_id LEFT JOIN project.projects p ON p.id = w.project_id JOIN inventory.items i ON i.id = a.item_id
	LEFT JOIN project.wbs_codes c ON c.id = a.wbs_id LEFT JOIN inventory.stock_counts n ON n.id = a.count_id
	LEFT JOIN inventory.transfer_discrepancies d ON d.adjustment_id = a.id LEFT JOIN inventory.sto_lines l ON l.id = d.sto_line_id LEFT JOIN inventory.stock_transfer_orders t ON t.id = l.sto_id
	JOIN iam.users u ON u.id = a.created_by`

func (s *Service) ListAdjustments(w http.ResponseWriter, r *http.Request) error {
	u := auth.Current(r.Context())
	var out []AdjustmentSummary
	err := s.db.InTx(r.Context(), u.Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[AdjustmentSummary](r.Context(), tx, adjustmentSQL+` ORDER BY a.created_at DESC, a.id LIMIT 300`)
		return err
	})
	if err != nil {
		return err
	}
	if u.HidesCost {
		for i := range out {
			out[i].Amount = nil
		}
	}
	return httpx.JSON(w, http.StatusOK, out)
}

func (s *Service) GetAdjustment(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondAdjustment(w, r, http.StatusOK, id)
}

func adjustmentDoc(kind string) string {
	if kind == writeOffSite || kind == writeOffHQ {
		return docWriteOff
	}
	return docWriteDown
}

func (s *Service) respondAdjustment(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var a Adjustment
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		list, err := db.List[AdjustmentSummary](ctx, tx, adjustmentSQL+` WHERE a.id = $1`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return httpx.ErrNotFound
		}
		a.AdjustmentSummary = list[0]
		a.Route, err = approval.LatestRoute(ctx, tx, adjustmentDoc(a.Kind), id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	a.CanEdit = u.ID == a.CreatorID && (a.Status == "DRAFT" || a.Status == "RETURNED")
	if u.HidesCost {
		a.Amount = nil
	}
	return httpx.JSON(w, status, a)
}

// adjustmentTarget คือสิ่งที่ใบปรับยอดกระทบ หลังตรวจสิทธิ์และตีราคาแล้ว
type adjustmentTarget struct {
	Kind   string
	Key    Key
	Qty    decimal.Decimal
	Amount decimal.Decimal
}

// resolve ตรวจสิทธิ์ของผู้จัดทำ ตรวจยอดที่ปรับได้ และตีราคา id คือใบที่กำลังแก้ หรือ uuid.Nil เมื่อสร้างใหม่
func (in AdjustmentInput) resolve(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID) (t adjustmentTarget, err error) {
	if in.DiscrepancyID != nil {
		if !u.HasRole("WAREHOUSE_OFFICER") {
			return t, httpx.ErrForbidden
		}
		transit, err := centralWarehouse(ctx, tx, "IN_TRANSIT")
		if err != nil {
			return t, err
		}
		t = adjustmentTarget{Kind: writeOffHQ, Key: Key{WarehouseID: transit.ID}}
		var free bool
		err = tx.QueryRow(ctx, `
			SELECT l.item_id, d.missing_qty, d.value, d.resolved_at IS NULL AND (d.adjustment_id IS NULL OR d.adjustment_id = $2)
			FROM inventory.transfer_discrepancies d JOIN inventory.sto_lines l ON l.id = d.sto_line_id WHERE d.id = $1 FOR UPDATE OF d`, in.DiscrepancyID, id).
			Scan(&t.Key.ItemID, &t.Qty, &t.Amount, &free)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && !free {
			return t, httpx.Invalid(map[string]string{"discrepancyId": "รายการของขาดนี้มีใบตัดสูญหายแล้ว"})
		}
		return t, err
	}

	house, err := warehouse(ctx, tx, `w.id = $1 AND w.kind <> 'IN_TRANSIT'`, in.WarehouseID)
	if err != nil {
		return t, httpx.Invalid(map[string]string{"warehouseId": "โปรดเลือกคลัง"})
	}
	t = adjustmentTarget{Kind: in.Kind, Key: Key{WarehouseID: house.ID, ItemID: in.ItemID, WBSID: in.WBSID}, Qty: in.Qty, Amount: in.Amount}
	if in.Kind != docWriteOff {
		if !u.Can("stock_valuation", "CREATE") {
			return t, httpx.ErrForbidden
		}
		if house.Kind != "HQ" {
			return t, httpx.Invalid(map[string]string{"warehouseId": "ตั้งค่าเผื่อได้เฉพาะคลัง HQ"})
		}
		return t, t.checkAllowance(ctx, tx)
	}
	if !keepsWarehouse(u, house) {
		return t, httpx.ErrForbidden
	}
	t.Kind = writeOffHQ
	if house.Kind == "SITE" {
		t.Kind = writeOffSite
	}
	if in.CountID != nil {
		var ok bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM inventory.stock_counts n JOIN inventory.stock_count_lines l ON l.count_id = n.id
			  WHERE n.id = $1 AND n.warehouse_id = $2 AND l.item_id = $3 AND n.status = 'RECONCILED')`, in.CountID, house.ID, in.ItemID).Scan(&ok); err != nil {
			return t, err
		}
		if !ok {
			return t, httpx.Invalid(map[string]string{"countId": "ใบตรวจนับนี้ยังไม่ได้รับการยืนยัน หรือไม่มีสินค้านี้"})
		}
	}
	t.Amount, err = t.value(ctx, tx)
	if errors.Is(err, ErrInsufficientStock) {
		return t, httpx.Invalid(map[string]string{"qty": "จำนวนเกินของที่ไม่ถูกจองในคลัง"})
	}
	return t, err
}

// value ตีราคาของที่จะตัดด้วยต้นทุนเฉลี่ยขณะนี้
func (t adjustmentTarget) value(ctx context.Context, tx pgx.Tx) (decimal.Decimal, error) {
	var b balance
	err := tx.QueryRow(ctx, `
		SELECT on_hand, total_value, reserved FROM inventory.stock_balances WHERE warehouse_id = $1 AND item_id = $2 AND wbs_id IS NOT DISTINCT FROM $3 FOR UPDATE`,
		t.Key.WarehouseID, t.Key.ItemID, t.Key.WBSID).Scan(&b.Qty, &b.Value, &b.Reserved)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && t.Qty.GreaterThan(b.available()) {
		return decimal.Zero, ErrInsufficientStock
	}
	if err != nil {
		return decimal.Zero, err
	}
	_, value, err := b.Take(t.Qty)
	return value, err
}

// checkAllowance ค่าเผื่อรวมต้องไม่เกินมูลค่าสต็อก และกลับรายการได้ไม่เกินค่าเผื่อที่ตั้งไว้ (TAS 2)
func (t adjustmentTarget) checkAllowance(ctx context.Context, tx pgx.Tx) error {
	if _, err := tx.Exec(ctx, `SELECT 1 FROM inventory.stock_balances WHERE warehouse_id = $1 AND item_id = $2 FOR UPDATE`, t.Key.WarehouseID, t.Key.ItemID); err != nil {
		return err
	}
	var value, allowance decimal.Decimal
	err := tx.QueryRow(ctx, `
		SELECT coalesce((SELECT sum(total_value) FROM inventory.stock_balances WHERE warehouse_id = w.id AND item_id = i.id), 0), `+allowanceSQL+`
		FROM inventory.warehouses w, inventory.items i WHERE w.id = $1 AND i.id = $2`, t.Key.WarehouseID, t.Key.ItemID).Scan(&value, &allowance)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.Invalid(map[string]string{"itemId": "โปรดเลือกสินค้า"})
	}
	if err != nil {
		return err
	}
	if t.Kind == writeReversal && t.Amount.GreaterThan(allowance) {
		return httpx.Invalid(map[string]string{"amount": "กลับรายการได้ไม่เกินค่าเผื่อที่ตั้งไว้ " + allowance.StringFixed(2)})
	}
	if t.Kind == writeDown && t.Amount.GreaterThan(value.Sub(allowance)) {
		return httpx.Invalid(map[string]string{"amount": "ตั้งค่าเผื่อเพิ่มได้ไม่เกิน " + value.Sub(allowance).StringFixed(2)})
	}
	return nil
}

func (s *Service) CreateAdjustment(w http.ResponseWriter, r *http.Request) error {
	var in AdjustmentInput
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
			t, err := in.resolve(ctx, tx, u, uuid.Nil)
			if err != nil {
				return id, err
			}
			docNo, err := db.NextDocNo(ctx, tx, "ADJ")
			if err != nil {
				return id, err
			}
			if err := tx.QueryRow(ctx, `
				INSERT INTO inventory.stock_adjustments (doc_no, kind, warehouse_id, item_id, wbs_id, qty, amount, count_id, reason, document_date, created_by)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING id`, docNo, t.Kind, t.Key.WarehouseID, t.Key.ItemID, t.Key.WBSID, t.Qty, t.Amount, in.CountID, in.Reason, in.DocumentDate, u.ID).
				Scan(&id); err != nil {
				return id, err
			}
			if in.DiscrepancyID != nil {
				if _, err := tx.Exec(ctx, `UPDATE inventory.transfer_discrepancies SET adjustment_id = $2 WHERE id = $1`, in.DiscrepancyID, id); err != nil {
					return id, err
				}
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", adjustmentDoc(t.Kind), id.String(), map[string]any{"doc_no": docNo, "kind": t.Kind, "qty": t.Qty, "amount": t.Amount})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondAdjustment(w, r, http.StatusCreated, id)
}

type lockedAdjustment struct {
	adjustmentTarget
	DocNo, Status, Reason, DocumentDate string
	CountID, DiscrepancyID              *uuid.UUID
	Creator                             uuid.UUID
	Project                             *uuid.UUID
	WarehouseKind                       string
	Version                             int
}

func lockAdjustment(ctx context.Context, tx pgx.Tx, id uuid.UUID) (a lockedAdjustment, err error) {
	err = tx.QueryRow(ctx, `
		SELECT a.kind, a.warehouse_id, a.item_id, a.wbs_id, a.qty, a.amount, a.doc_no, a.status, a.reason, a.document_date::text, a.count_id,
		  (SELECT id FROM inventory.transfer_discrepancies WHERE adjustment_id = a.id), a.created_by, w.project_id, w.kind, a.version
		FROM inventory.stock_adjustments a JOIN inventory.warehouses w ON w.id = a.warehouse_id WHERE a.id = $1 FOR UPDATE OF a`, id).
		Scan(&a.Kind, &a.Key.WarehouseID, &a.Key.ItemID, &a.Key.WBSID, &a.Qty, &a.Amount, &a.DocNo, &a.Status, &a.Reason, &a.DocumentDate, &a.CountID,
			&a.DiscrepancyID, &a.Creator, &a.Project, &a.WarehouseKind, &a.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		err = httpx.ErrNotFound
	}
	return a, err
}

func (a lockedAdjustment) editableBy(user uuid.UUID, version int) error {
	if a.Creator != user {
		return httpx.ErrForbidden
	}
	if a.Version != version || a.Status != "DRAFT" && a.Status != "RETURNED" {
		return httpx.ErrConflict
	}
	return nil
}

func (s *Service) UpdateAdjustment(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in AdjustmentInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		a, err := lockAdjustment(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := a.editableBy(u.ID, in.Version); err != nil {
			return err
		}
		in.DiscrepancyID, in.CountID = a.DiscrepancyID, a.CountID // ที่มาของเอกสารเปลี่ยนไม่ได้
		t, err := in.resolve(ctx, tx, u, id)
		if err != nil {
			return err
		}
		if adjustmentDoc(t.Kind) != adjustmentDoc(a.Kind) {
			return httpx.Invalid(map[string]string{"kind": "เปลี่ยนระหว่างใบตัดสูญหายกับใบตั้งค่าเผื่อไม่ได้"})
		}
		if _, err := tx.Exec(ctx, `
			UPDATE inventory.stock_adjustments SET kind = $2, warehouse_id = $3, item_id = $4, wbs_id = $5, qty = $6, amount = $7, reason = $8, document_date = $9, version = version + 1 WHERE id = $1`,
			id, t.Kind, t.Key.WarehouseID, t.Key.ItemID, t.Key.WBSID, t.Qty, t.Amount, in.Reason, in.DocumentDate); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", adjustmentDoc(t.Kind), id.String(), map[string]any{"doc_no": a.DocNo, "qty": t.Qty, "amount": t.Amount})
	})
	if err != nil {
		return err
	}
	return s.respondAdjustment(w, r, http.StatusOK, id)
}

func (s *Service) SubmitAdjustment(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		a, err := lockAdjustment(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := a.editableBy(u.ID, version); err != nil {
			return err
		}
		amount, variant := a.Amount, "ANY"
		switch {
		case adjustmentDoc(a.Kind) == docWriteDown:
			err = a.checkAllowance(ctx, tx)
		case a.DiscrepancyID != nil:
			variant = "HQ"
		default:
			variant = "HQ"
			if a.Kind == writeOffSite {
				variant = "SITE"
			}
			if amount, err = a.value(ctx, tx); errors.Is(err, ErrInsufficientStock) {
				err = errStockShort
			}
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE inventory.stock_adjustments SET status = 'PENDING_APPROVAL', amount = $2, version = version + 1 WHERE id = $1`, id, amount); err != nil {
			return err
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{
			DocType: adjustmentDoc(a.Kind), DocID: id, DocNo: a.DocNo, Title: a.Reason, Variant: variant, ProjectID: a.Project, Amount: amount, RoutedAmount: amount, CreatedBy: u.ID,
		})
	})
	if err != nil {
		return err
	}
	return s.respondAdjustment(w, r, http.StatusOK, id)
}

// onAdjustmentDecided ตัดของสูญหายออกจากคลังเมื่ออนุมัติครบ ของไซต์เป็นต้นทุนจริงแต่ไม่นับใน POC ของ HQ และระหว่างส่งไม่กระทบงบโครงการ
// ค่าเผื่อไม่เปลี่ยนต้นทุนเฉลี่ย จึงเก็บแยกจากมูลค่าสต็อก
func (s *Service) onAdjustmentDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, actor uuid.UUID) error {
	a, err := lockAdjustment(ctx, tx, id)
	if err != nil {
		return err
	}
	if outcome != approval.Approved {
		if outcome == approval.Rejected { // ปล่อยรายการของขาดให้ทำใบใหม่ได้
			if _, err := tx.Exec(ctx, `UPDATE inventory.transfer_discrepancies SET adjustment_id = NULL WHERE adjustment_id = $1`, id); err != nil {
				return err
			}
		}
		_, err := tx.Exec(ctx, `UPDATE inventory.stock_adjustments SET status = $2, version = version + 1 WHERE id = $1`, id, outcome)
		return err
	}
	posting, err := finance.PostingDate(ctx, tx, a.DocumentDate)
	if err != nil {
		return err
	}
	amount := a.Amount
	if adjustmentDoc(a.Kind) == docWriteDown {
		if err := a.checkAllowance(ctx, tx); err != nil {
			return httpx.NewError(http.StatusConflict, "ALLOWANCE_CHANGED", "มูลค่าสต็อกหรือค่าเผื่อเปลี่ยนไปแล้ว โปรดส่งกลับให้ผู้จัดทำแก้ยอด")
		}
	} else if amount, err = a.writeOff(ctx, tx, Doc{Type: docWriteOff, ID: id, DocumentDate: a.DocumentDate, PostingDate: posting, By: actor}); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE inventory.stock_adjustments SET status = 'APPROVED', amount = $2, posting_date = $3, version = version + 1 WHERE id = $1`, id, amount, posting)
	return err
}

func (a lockedAdjustment) writeOff(ctx context.Context, tx pgx.Tx, doc Doc) (decimal.Decimal, error) {
	if a.DiscrepancyID != nil {
		if err := resolveDiscrepancy(ctx, tx, *a.DiscrepancyID); err != nil {
			return a.Amount, err
		}
		if err := Lock(ctx, tx, a.Key); err != nil {
			return a.Amount, err
		}
		return a.Amount, takeExact(ctx, tx, a.Key, "WRITE_OFF", a.Qty, a.Amount, doc)
	}
	if a.Project != nil {
		if _, err := cost.Lock(ctx, tx, *a.Project, *a.Key.WBSID); err != nil {
			return a.Amount, err
		}
	}
	if err := Lock(ctx, tx, a.Key); err != nil {
		return a.Amount, err
	}
	value, err := Take(ctx, tx, a.Key, "WRITE_OFF", a.Qty, doc)
	if errors.Is(err, ErrInsufficientStock) {
		return value, errStockShort
	}
	if err != nil || a.Project == nil {
		return value, err
	}
	_, err = cost.Post(ctx, tx, cost.Entry{ProjectID: *a.Project, WBSID: *a.Key.WBSID, Event: "WRITE_OFF", SourceType: docWriteOff, SourceID: doc.ID, Uninstalled: value.Neg(), Actual: value,
		ExcludeFromPOC: true, DocumentDate: doc.DocumentDate, PostingDate: doc.PostingDate, By: doc.By})
	return value, err
}

// resolveDiscrepancy ปิดรายการของขาด และปิดใบโอนกับใบเบิกเมื่อไม่มีของขาดค้างแล้ว
func resolveDiscrepancy(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	if _, err := tx.Exec(ctx, `UPDATE inventory.transfer_discrepancies SET resolved_at = now() WHERE id = $1`, id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
		WITH t AS (
		  UPDATE inventory.stock_transfer_orders t SET status = 'RECEIVED', version = version + 1
		  WHERE id = (SELECT l.sto_id FROM inventory.transfer_discrepancies d JOIN inventory.sto_lines l ON l.id = d.sto_line_id WHERE d.id = $1)
		    AND NOT EXISTS (SELECT 1 FROM inventory.transfer_discrepancies d JOIN inventory.sto_lines l ON l.id = d.sto_line_id WHERE l.sto_id = t.id AND d.resolved_at IS NULL)
		  RETURNING mr_id)
		UPDATE inventory.material_requisitions m SET status = 'RECEIVED', version = m.version + 1 FROM t WHERE m.id = t.mr_id`, id)
	return err
}
