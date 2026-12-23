package inventory

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/httpx"
)

var errCounting = httpx.NewError(http.StatusConflict, "COUNT_IN_PROGRESS", "คลังนี้กำลังตรวจนับ จึงรับหรือจ่ายของไม่ได้จนกว่าจะส่งผลนับ")

// Key คือยอดสต็อกหนึ่งแถว คลังหน้างานแยกตาม WBS เพื่อให้มูลค่าสต็อกเท่ากับถัง Uninstalled ของ WBS นั้น คลัง HQ และของระหว่างทางไม่มี WBS
type Key struct {
	WarehouseID uuid.UUID
	ItemID      uuid.UUID
	WBSID       *uuid.UUID
}

func (k Key) order(o Key) int {
	wbs := func(id *uuid.UUID) string {
		if id == nil {
			return ""
		}
		return id.String()
	}
	return cmp.Or(cmp.Compare(k.WarehouseID.String(), o.WarehouseID.String()), cmp.Compare(k.ItemID.String(), o.ItemID.String()), cmp.Compare(wbs(k.WBSID), wbs(o.WBSID)))
}

// Doc คือเอกสารต้นเหตุของความเคลื่อนไหว
type Doc struct {
	Type         string
	ID           uuid.UUID
	DocumentDate string
	PostingDate  string
	By           uuid.UUID
}

type balance struct {
	Stock
	Reserved decimal.Decimal
}

func (b balance) available() decimal.Decimal { return b.Qty.Sub(b.Reserved) }

// Lock ล็อกยอดสต็อกทุกแถวที่เอกสารจะแตะ เรียงลำดับเดียวกันเสมอเพื่อไม่ให้เกิด deadlock (SDS หมวด 5) ต้องเรียกก่อน Receive และ Take
// คลังที่กำลังตรวจนับถูกพัก เพื่อให้ผลนับเทียบกับยอดในระบบได้
func Lock(ctx context.Context, tx pgx.Tx, keys ...Key) error {
	return lockKeys(ctx, tx, true, keys)
}

// lockKeys ล็อกยอดสต็อก moving เป็นเท็จเมื่อแค่จองของ ซึ่งทำได้ระหว่างตรวจนับเพราะยอดในคลังไม่เปลี่ยน
func lockKeys(ctx context.Context, tx pgx.Tx, moving bool, keys []Key) error {
	keys = slices.Clone(keys)
	slices.SortFunc(keys, Key.order)
	var last uuid.UUID
	for _, k := range keys {
		if moving && k.WarehouseID != last {
			if _, err := tx.Exec(ctx, `SELECT 1 FROM inventory.warehouses WHERE id = $1 FOR SHARE`, k.WarehouseID); err != nil {
				return err
			}
			var counting bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM inventory.stock_counts WHERE warehouse_id = $1 AND status = 'COUNTING')`, k.WarehouseID).Scan(&counting); err != nil {
				return err
			}
			if counting {
				return errCounting
			}
			last = k.WarehouseID
		}
		if _, err := lockBalance(ctx, tx, k); err != nil {
			return err
		}
	}
	return nil
}

func lockBalance(ctx context.Context, tx pgx.Tx, k Key) (b balance, err error) {
	const query = `
		SELECT on_hand, total_value, reserved FROM inventory.stock_balances
		WHERE warehouse_id = $1 AND item_id = $2 AND wbs_id IS NOT DISTINCT FROM $3 FOR UPDATE`
	err = tx.QueryRow(ctx, query, k.WarehouseID, k.ItemID, k.WBSID).Scan(&b.Qty, &b.Value, &b.Reserved)
	if !errors.Is(err, pgx.ErrNoRows) {
		return b, err
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO inventory.stock_balances (warehouse_id, item_id, wbs_id) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, k.WarehouseID, k.ItemID, k.WBSID); err != nil {
		return b, err
	}
	err = tx.QueryRow(ctx, query, k.WarehouseID, k.ItemID, k.WBSID).Scan(&b.Qty, &b.Value, &b.Reserved)
	return b, err
}

// Receive เพิ่มของเข้าคลังด้วยมูลค่าที่กำหนด
func Receive(ctx context.Context, tx pgx.Tx, k Key, movement string, qty, value decimal.Decimal, doc Doc) error {
	return move(ctx, tx, k, movement, qty, value, decimal.Zero, doc)
}

// Take ตัดของที่ยังไม่ถูกจองออกด้วยต้นทุนเฉลี่ย และคืนมูลค่าที่ตัด
func Take(ctx context.Context, tx pgx.Tx, k Key, movement string, qty decimal.Decimal, doc Doc) (decimal.Decimal, error) {
	b, err := lockBalance(ctx, tx, k)
	if err != nil {
		return decimal.Zero, err
	}
	if qty.GreaterThan(b.available()) {
		return decimal.Zero, ErrInsufficientStock
	}
	_, value, err := b.Take(qty)
	if err != nil {
		return decimal.Zero, err
	}
	return value, move(ctx, tx, k, movement, qty.Neg(), value.Neg(), decimal.Zero, doc)
}

// takeReserved ตัดของที่จองไว้ออก และคืนมูลค่าที่ตัด
func takeReserved(ctx context.Context, tx pgx.Tx, k Key, movement string, qty decimal.Decimal, doc Doc) (decimal.Decimal, error) {
	b, err := lockBalance(ctx, tx, k)
	if err != nil {
		return decimal.Zero, err
	}
	_, value, err := b.Take(qty)
	if err != nil {
		return decimal.Zero, err
	}
	return value, move(ctx, tx, k, movement, qty.Neg(), value.Neg(), qty.Neg(), doc)
}

// takeExact ตัดของออกด้วยมูลค่าเฉพาะของล็อตนั้น ใช้กับของระหว่างทางซึ่งแต่ละใบโอนมีมูลค่าของตัวเอง
func takeExact(ctx context.Context, tx pgx.Tx, k Key, movement string, qty, value decimal.Decimal, doc Doc) error {
	return move(ctx, tx, k, movement, qty.Neg(), value.Neg(), decimal.Zero, doc)
}

func move(ctx context.Context, tx pgx.Tx, k Key, movement string, qty, value, reserved decimal.Decimal, doc Doc) error {
	if qty.IsZero() {
		return nil
	}
	tag, err := tx.Exec(ctx, `
		UPDATE inventory.stock_balances SET on_hand = on_hand + $4, total_value = total_value + $5, reserved = reserved + $6
		WHERE warehouse_id = $1 AND item_id = $2 AND wbs_id IS NOT DISTINCT FROM $3`, k.WarehouseID, k.ItemID, k.WBSID, qty, value, reserved)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errors.New("stock balance is not locked before posting")
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO inventory.stock_movements (warehouse_id, item_id, wbs_id, movement_type, qty, value, source_type, source_id, document_date, posting_date, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`, k.WarehouseID, k.ItemID, k.WBSID, movement, qty, value, doc.Type, doc.ID, doc.DocumentDate, doc.PostingDate, doc.By)
	return err
}

func reserve(ctx context.Context, tx pgx.Tx, k Key, qty decimal.Decimal) error {
	_, err := tx.Exec(ctx, `
		UPDATE inventory.stock_balances SET reserved = reserved + $4 WHERE warehouse_id = $1 AND item_id = $2 AND wbs_id IS NOT DISTINCT FROM $3`, k.WarehouseID, k.ItemID, k.WBSID, qty)
	return err
}

// Warehouse คือคลังหนึ่งคลัง ProjectID เป็น nil สำหรับคลัง HQ และของระหว่างทาง
type Warehouse struct {
	ID        uuid.UUID  `json:"id"`
	Code      string     `json:"code"`
	Name      string     `json:"name"`
	Kind      string     `json:"kind"`
	ProjectID *uuid.UUID `json:"projectId"`
}

const warehouseSQL = `
	SELECT w.id, w.code, w.name || coalesce(' ' || p.name, ''), w.kind, w.project_id
	FROM inventory.warehouses w LEFT JOIN project.projects p ON p.id = w.project_id`

func warehouse(ctx context.Context, tx pgx.Tx, where string, args ...any) (w Warehouse, err error) {
	err = tx.QueryRow(ctx, warehouseSQL+` WHERE `+where, args...).Scan(&w.ID, &w.Code, &w.Name, &w.Kind, &w.ProjectID)
	if errors.Is(err, pgx.ErrNoRows) {
		err = httpx.ErrNotFound
	}
	return w, err
}

func siteWarehouse(ctx context.Context, tx pgx.Tx, project uuid.UUID) (Warehouse, error) {
	return warehouse(ctx, tx, `w.kind = 'SITE' AND w.project_id = $1`, project)
}

func centralWarehouse(ctx context.Context, tx pgx.Tx, kind string) (Warehouse, error) {
	return warehouse(ctx, tx, `w.kind = $1`, kind)
}

// counting คืนคลังที่ผู้ใช้กำลังร่วมตรวจนับอยู่ ผู้ตรวจนับต้องไม่เห็นยอดในระบบจนกว่าจะส่งผลนับ (FR-3.5 Blind Count)
func counting(ctx context.Context, tx pgx.Tx, user uuid.UUID) ([]uuid.UUID, error) {
	return listIDs(ctx, tx, `SELECT warehouse_id FROM inventory.stock_counts WHERE status = 'COUNTING' AND $1 IN (counter_id, witness_id)`, user)
}

func listIDs(ctx context.Context, tx pgx.Tx, sql string, args ...any) ([]uuid.UUID, error) {
	rows, err := tx.Query(ctx, sql, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
}

// LogSubstitute บันทึกการรับของแทนตาม SOD-02 ให้ผู้ตรวจสอบตรวจทานทุกเดือน ผู้ตรวจของคลัง HQ มาจากพารามิเตอร์ (O1)
func LogSubstitute(ctx context.Context, tx pgx.Tx, docType string, doc uuid.UUID, docNo string, project *uuid.UUID, reason string, user uuid.UUID) error {
	if _, err := tx.Exec(ctx, `
		INSERT INTO core.control_exceptions (exception_type, doc_type, doc_id, project_id, reviewer_role, detail, raised_by)
		SELECT 'SUBSTITUTE_RECEIVER', $1, $2, $3, CASE WHEN $3::uuid IS NULL THEN value #>> '{}' ELSE 'INTERNAL_AUDIT' END, $4, $5
		FROM core.system_control_parameters WHERE key = 'hq_gr_exception_reviewer_role'`, docType, doc, project, map[string]any{"doc_no": docNo, "reason": reason}, user); err != nil {
		return err
	}
	return audit.Write(ctx, tx, user, "SUBSTITUTE_RECEIVER", docType, doc.String(), map[string]any{"doc_no": docNo, "reason": reason})
}
