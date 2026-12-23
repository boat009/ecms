package inventory

import (
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/valid"
)

// ListWarehouses คืนคลัง HQ คลังระหว่างทาง และคลังหน้างานในขอบเขตของผู้ใช้
func (s *Service) ListWarehouses(w http.ResponseWriter, r *http.Request) error {
	var out []Warehouse
	err := s.db.InTx(r.Context(), auth.Current(r.Context()).Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[Warehouse](r.Context(), tx, warehouseSQL+` ORDER BY w.kind <> 'HQ', w.kind = 'IN_TRANSIT', w.code`)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// StockRow คือยอดหนึ่งแถว จำนวนเป็นค่าว่างเมื่อผู้ใช้กำลังตรวจนับคลังนี้ มูลค่าเป็นค่าว่างเมื่อไม่มีสิทธิ์เห็นต้นทุน
type StockRow struct {
	WarehouseID  uuid.UUID        `json:"warehouseId"`
	ItemID       uuid.UUID        `json:"itemId"`
	ItemCode     string           `json:"itemCode"`
	ItemName     string           `json:"itemName"`
	Unit         string           `json:"unit"`
	WBSID        *uuid.UUID       `json:"wbsId"`
	WBSCode      *string          `json:"wbsCode"`
	WBSName      *string          `json:"wbsName"`
	OnHand       *decimal.Decimal `json:"onHand"`
	Reserved     *decimal.Decimal `json:"reserved"`
	Available    *decimal.Decimal `json:"available"`
	Value        *decimal.Decimal `json:"value"`
	AverageCost  *decimal.Decimal `json:"averageCost"`
	ReorderPoint *decimal.Decimal `json:"reorderPoint"`
	ReorderQty   *decimal.Decimal `json:"reorderQty"`
	Counting     bool             `json:"counting"`
}

// ListStock คืนยอดของคลังเดียว หรือคลัง HQ เมื่อไม่ระบุ
func (s *Service) ListStock(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var wanted *uuid.UUID
	if q := r.URL.Query().Get("warehouseId"); q != "" {
		id, err := uuid.Parse(q)
		if err != nil {
			return httpx.ErrNotFound
		}
		wanted = &id
	}
	var out []StockRow
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		blind, err := counting(ctx, tx, u.ID)
		if err != nil {
			return err
		}
		out, err = db.List[StockRow](ctx, tx, `
			SELECT b.warehouse_id, i.id, i.code, i.name || ' ' || i.spec, i.unit, c.id, c.code, c.name_th,
			  CASE WHEN x.shown THEN b.on_hand END, CASE WHEN x.shown THEN b.reserved END, CASE WHEN x.shown THEN b.on_hand - b.reserved END,
			  CASE WHEN x.shown AND NOT $3 THEN b.total_value END, CASE WHEN x.shown AND NOT $3 AND b.on_hand > 0 THEN round(b.total_value / b.on_hand, 6) END,
			  b.reorder_point, b.reorder_qty, EXISTS (SELECT 1 FROM inventory.stock_counts n WHERE n.warehouse_id = b.warehouse_id AND n.status = 'COUNTING')
			FROM inventory.stock_balances b JOIN inventory.warehouses w ON w.id = b.warehouse_id JOIN inventory.items i ON i.id = b.item_id
			LEFT JOIN project.wbs_codes c ON c.id = b.wbs_id CROSS JOIN LATERAL (SELECT b.warehouse_id <> ALL ($2) AS shown) x
			WHERE CASE WHEN $1::uuid IS NULL THEN w.kind = 'HQ' ELSE w.id = $1 END AND (b.on_hand > 0 OR b.reorder_point IS NOT NULL OR NOT x.shown)
			ORDER BY i.code, c.code`, wanted, blind, u.HidesCost)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

type Movement struct {
	ID           int64            `json:"id"`
	Type         string           `json:"type"`
	WBSCode      *string          `json:"wbsCode"`
	Qty          decimal.Decimal  `json:"qty"`
	Value        *decimal.Decimal `json:"value"`
	SourceNo     string           `json:"sourceNo"`
	DocumentDate string           `json:"documentDate"`
	PostingDate  string           `json:"postingDate"`
	CreatedBy    string           `json:"createdBy"`
	CreatedAt    time.Time        `json:"createdAt"`
}

// ListMovements คือบัตรคุมสินค้าหนึ่งรายการในคลังหนึ่งคลัง
func (s *Service) ListMovements(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	house, err := uuid.Parse(r.URL.Query().Get("warehouseId"))
	if err != nil {
		return httpx.ErrNotFound
	}
	item, err := uuid.Parse(r.URL.Query().Get("itemId"))
	if err != nil {
		return httpx.ErrNotFound
	}
	var out []Movement
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		if _, err := warehouse(ctx, tx, `w.id = $1`, house); err != nil {
			return err
		}
		blind, err := counting(ctx, tx, u.ID)
		if err != nil {
			return err
		}
		out, err = db.List[Movement](ctx, tx, `
			SELECT v.id, v.movement_type, c.code, v.qty, CASE WHEN NOT $4 THEN v.value END, coalesce(CASE v.source_type
			    WHEN 'GR' THEN (SELECT doc_no FROM procurement.goods_receipts WHERE id = v.source_id)
			    WHEN 'STO' THEN (SELECT doc_no FROM inventory.stock_transfer_orders WHERE id = v.source_id)
			    WHEN 'ISSUE' THEN (SELECT doc_no FROM inventory.material_issues WHERE id = v.source_id)
			    WHEN 'WRITE_OFF' THEN (SELECT doc_no FROM inventory.stock_adjustments WHERE id = v.source_id) END, ''),
			  v.document_date::text, v.posting_date::text, u.display_name, v.created_at
			FROM inventory.stock_movements v LEFT JOIN project.wbs_codes c ON c.id = v.wbs_id JOIN iam.users u ON u.id = v.created_by
			WHERE v.warehouse_id = $1 AND v.item_id = $2 AND v.warehouse_id <> ALL ($3) ORDER BY v.id DESC LIMIT 300`, house, item, blind, u.HidesCost)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// SetReorderLevel ตั้งจุดสั่งซื้อของสินค้าในคลัง HQ ระบบจะร่างใบขอซื้อเติมคลังเมื่อของต่ำกว่าจุดนี้ (FR-3.2)
func (s *Service) SetReorderLevel(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		ItemID uuid.UUID        `json:"itemId"`
		Point  *decimal.Decimal `json:"reorderPoint"`
		Qty    *decimal.Decimal `json:"reorderQty"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if !u.HasRole("WAREHOUSE_OFFICER", "WAREHOUSE_MANAGER") {
		return httpx.ErrForbidden
	}
	f := valid.Fields{}
	f.Check((in.Point == nil) == (in.Qty == nil), "reorderQty", "ต้องระบุทั้งจุดสั่งซื้อและจำนวนที่สั่ง หรือเว้นว่างทั้งคู่")
	f.Check(in.Point == nil || valid.Decimal(*in.Point, 4), "reorderPoint", "ต้องไม่ติดลบและมีทศนิยมไม่เกิน 4 ตำแหน่ง")
	f.Check(in.Qty == nil || valid.Decimal(*in.Qty, 4) && in.Qty.Sign() > 0, "reorderQty", "ต้องมากกว่า 0 และมีทศนิยมไม่เกิน 4 ตำแหน่ง")
	if err := f.Err(); err != nil {
		return err
	}
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		if err := checkConsumable(ctx, tx, f, []QtyLine{{ItemID: in.ItemID}}); err != nil {
			return err
		}
		if f.Err() != nil {
			return httpx.Invalid(map[string]string{"itemId": "เลือกได้เฉพาะวัสดุสิ้นเปลืองที่เปิดใช้งาน"})
		}
		hq, err := centralWarehouse(ctx, tx, "HQ")
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO inventory.stock_balances (warehouse_id, item_id, reorder_point, reorder_qty) VALUES ($1, $2, $3, $4)
			ON CONFLICT ON CONSTRAINT stock_balances_key DO UPDATE SET reorder_point = excluded.reorder_point, reorder_qty = excluded.reorder_qty`, hq.ID, in.ItemID, in.Point, in.Qty); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "SET_REORDER_LEVEL", docItem, in.ItemID.String(), map[string]any{"reorder_point": in.Point, "reorder_qty": in.Qty})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

type AgingRow struct {
	ItemID      uuid.UUID         `json:"itemId"`
	ItemCode    string            `json:"itemCode"`
	ItemName    string            `json:"itemName"`
	Unit        string            `json:"unit"`
	OnHand      decimal.Decimal   `json:"onHand"`
	Value       decimal.Decimal   `json:"value"`
	Buckets     []decimal.Decimal `json:"buckets"` // จำนวนของอายุ 0-90, 91-180, 181-365 และเกิน 365 วัน
	LastReceipt *string           `json:"lastReceipt"`
	LastIssue   *string           `json:"lastIssue"`
	Allowance   decimal.Decimal   `json:"allowance"`
}

// allowanceSQL คือค่าเผื่อคงเหลือของสินค้า i ในคลัง w
const allowanceSQL = `coalesce((SELECT sum(CASE a.kind WHEN 'WRITE_DOWN' THEN a.amount ELSE -a.amount END) FROM inventory.stock_adjustments a
	WHERE a.warehouse_id = w.id AND a.item_id = i.id AND a.kind IN ('WRITE_DOWN','WRITE_DOWN_REVERSAL') AND a.status = 'APPROVED'), 0)`

// Aging คือรายงานอายุสินค้าของคลัง HQ (TAS 2) ถือว่าของที่เหลืออยู่คือของที่รับเข้ามาล่าสุด
func (s *Service) Aging(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	if u.HidesCost {
		return httpx.ErrForbidden
	}
	var out []AgingRow
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		blind, err := counting(ctx, tx, u.ID)
		if err != nil {
			return err
		}
		out, err = db.List[AgingRow](ctx, tx, `
			WITH hq AS (SELECT b.item_id, b.on_hand, b.total_value, w.id AS warehouse_id FROM inventory.stock_balances b JOIN inventory.warehouses w ON w.id = b.warehouse_id AND w.kind = 'HQ'
			            WHERE b.on_hand > 0 AND w.id <> ALL ($2)),
			layers AS (
			  SELECT v.item_id, $1::date - v.document_date AS age, greatest(least(v.qty, hq.on_hand - coalesce(sum(v.qty) OVER (PARTITION BY v.item_id ORDER BY v.document_date DESC, v.id DESC
			    ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING), 0)), 0) AS qty
			  FROM inventory.stock_movements v JOIN hq ON hq.item_id = v.item_id AND hq.warehouse_id = v.warehouse_id WHERE v.qty > 0),
			aged AS (SELECT item_id, sum(qty) FILTER (WHERE age <= 90) AS a, sum(qty) FILTER (WHERE age BETWEEN 91 AND 180) AS b, sum(qty) FILTER (WHERE age BETWEEN 181 AND 365) AS c,
			         sum(qty) FILTER (WHERE age > 365) AS d FROM layers GROUP BY 1)
			SELECT i.id, i.code, i.name || ' ' || i.spec, i.unit, hq.on_hand, hq.total_value,
			  ARRAY[coalesce(aged.a, 0), coalesce(aged.b, 0), coalesce(aged.c, 0), coalesce(aged.d, 0)],
			  (SELECT max(document_date)::text FROM inventory.stock_movements v WHERE v.warehouse_id = hq.warehouse_id AND v.item_id = i.id AND v.qty > 0),
			  (SELECT max(document_date)::text FROM inventory.stock_movements v WHERE v.warehouse_id = hq.warehouse_id AND v.item_id = i.id AND v.qty < 0), `+allowanceSQL+`
			FROM hq JOIN inventory.warehouses w ON w.id = hq.warehouse_id JOIN inventory.items i ON i.id = hq.item_id LEFT JOIN aged ON aged.item_id = i.id
			ORDER BY coalesce(aged.d, 0) DESC, coalesce(aged.c, 0) DESC, i.code`, db.Today(), blind)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}
