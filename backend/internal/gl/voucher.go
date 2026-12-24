package gl

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/finance"
	"ecms/backend/internal/platform/db"
)

// generateLock กันการสร้าง JV พร้อมกันสองชุด ซึ่งจะเห็นยอดที่ลงแล้วไม่ตรงกัน
const generateLock = 710

// targetSQL คือยอดที่ GL ควรมีของเอกสารทุกใบ หนึ่งแถวต่อเหตุการณ์และ WBS ยอดติดลบคือกลับด้านเดบิตกับเครดิต
// ยอดยกมาไม่อยู่ในนี้ เพราะ ERP มียอดนั้นจากระบบเดิมแล้ว
//
// $1 คืองวดที่กำลังปิด หรือ NULL ในรอบปกติ รายการสิ้นงวดคิดเฉพาะตอนปิด เพราะตัวเลขของงวดที่เปิดอยู่ยังเปลี่ยนได้
const targetSQL = `
	SELECT CASE m.source_type WHEN 'STO' THEN CASE WHEN m.movement_type IN ('SHIP_OUT','TRANSIT_IN') THEN 'STO_SHIP' ELSE 'STO_RECEIVE' END ELSE m.source_type END AS source_type,
	  m.source_id, w.project_id, m.document_date, m.posting_date, m.wbs_id,
	  CASE m.movement_type WHEN 'PO_RECEIPT' THEN 'STOCK_RECEIPT_' || w.kind WHEN 'VENDOR_RETURN' THEN 'STOCK_RECEIPT_' || w.kind WHEN 'TRANSFER_RECEIPT' THEN 'RECEIVE_' || w.kind
	    WHEN 'SHIP_OUT' THEN 'SHIP_' || w.kind WHEN 'WRITE_OFF' THEN 'WRITE_OFF_' || w.kind ELSE 'MATERIAL_ISSUE' END AS event,
	  CASE WHEN m.movement_type IN ('PO_RECEIPT','VENDOR_RETURN','TRANSFER_RECEIPT') THEN m.value ELSE -m.value END AS amount
	FROM inventory.stock_movements m JOIN inventory.warehouses w ON w.id = m.warehouse_id
	WHERE m.movement_type IN ('PO_RECEIPT','VENDOR_RETURN','TRANSFER_RECEIPT','SHIP_OUT','WRITE_OFF','ISSUE','SITE_RETURN')
	UNION ALL
	-- ของที่เข้าระหว่างทางมากกว่ามูลค่าที่ออกจากคลังคือค่าขนส่ง หรืออุปกรณ์ที่ออกจากทะเบียนไซต์ซึ่งไม่ได้อยู่ในสต็อก
	SELECT 'STO_SHIP', m.source_id, NULL, min(m.document_date), min(m.posting_date), NULL,
	  CASE WHEN bool_or(m.movement_type = 'SHIP_OUT') THEN 'SHIP_FREIGHT' ELSE 'SHIP_EQUIPMENT' END, sum(m.value)
	FROM inventory.stock_movements m WHERE m.source_type = 'STO' AND m.movement_type IN ('SHIP_OUT','TRANSIT_IN') GROUP BY m.source_id
	UNION ALL
	SELECT 'STO_RECEIVE', m.source_id, NULL, min(m.document_date), min(m.posting_date), NULL, 'RECEIVE_EQUIPMENT', -sum(m.value)
	FROM inventory.stock_movements m WHERE m.source_type = 'STO' AND m.movement_type IN ('TRANSIT_OUT','TRANSFER_RECEIPT') GROUP BY m.source_id
	UNION ALL
	SELECT l.source_type, l.source_id, l.project_id, l.document_date, l.posting_date, l.wbs_id, CASE l.event WHEN 'RENTAL' THEN 'EQUIPMENT_RENT' WHEN 'PETTY_CASH' THEN 'PETTY_CASH_EXPENSE'
	  WHEN 'CERTIFY' THEN 'SUBCON_COST' WHEN 'LOSS' THEN 'EQUIPMENT_' || (SELECT kind FROM inventory.equipment_losses WHERE id = l.source_id) ELSE l.event END, l.delta_actual
	FROM cost.budget_ledger l WHERE l.event IN ('LABOR','RENTAL','PETTY_CASH','CERTIFY','REWORK','LOSS')
	UNION ALL
	SELECT 'SUBCON_IPC', i.id, i.project_id, i.document_date, i.posting_date, NULL, x.event, x.amount
	FROM subcon.ipcs i CROSS JOIN LATERAL (VALUES ('SUBCON_ADVANCE', i.advance_deduct), ('SUBCON_RETENTION', i.retention_deduct)) AS x(event, amount) WHERE i.status = 'POSTED_TO_AP'
	UNION ALL
	SELECT 'AP_INVOICE', i.id, i.project_id, i.document_date, i.posting_date, NULL, x.event, x.amount
	FROM finance.ap_invoices i CROSS JOIN LATERAL (VALUES
	  ('INVOICE_PO', CASE WHEN i.po_id IS NOT NULL THEN i.net_amount END), ('INVOICE_VARIANCE', CASE WHEN i.po_id IS NOT NULL THEN i.net_amount - i.received_amount END),
	  ('RETENTION_RELEASE', CASE WHEN i.retention_release_id IS NOT NULL THEN i.net_amount END), ('INPUT_VAT', i.vat_amount), ('WHT_PAYABLE', i.wht_amount)) AS x(event, amount)
	WHERE i.match_status IN ('MATCHED','UNLOCKED')
	UNION ALL
	SELECT 'AP_PAYMENT', id, NULL, paid_on, posting_date, NULL, 'PAYMENT', amount FROM finance.ap_payments WHERE status = 'PAID'
	UNION ALL
	SELECT 'AR_BILLING', b.id, b.project_id, b.document_date, b.posting_date, NULL, x.event, x.amount
	FROM finance.ar_billings b CROSS JOIN LATERAL (VALUES
	  ('BILL_' || b.kind, b.gross_amount), ('BILL_ADVANCE_DEDUCT', b.advance_deduct), ('BILL_RETENTION_DEDUCT', b.retention_deduct), ('OUTPUT_VAT', b.vat_amount)) AS x(event, amount)
	WHERE b.posting_date IS NOT NULL
	UNION ALL
	SELECT 'AR_RECEIPT', r.id, r.project_id, r.received_on, r.posting_date, NULL, x.event, x.amount
	FROM finance.ar_receipts r CROSS JOIN LATERAL (VALUES ('RECEIPT', r.amount), ('RECEIPT_WHT', r.wht_amount)) AS x(event, amount) WHERE r.voided_at IS NULL
	UNION ALL
	SELECT 'PETTY_CASH', id, project_id, document_date, posting_date, NULL, 'PETTY_CASH_REFILL', amount FROM finance.petty_cash_vouchers WHERE kind = 'REPLENISHMENT' AND status = 'APPROVED'
	UNION ALL
	SELECT 'PETTY_CASH_FUND', id, project_id, $2::date, $2::date, NULL, 'PETTY_CASH_FUND', imprest_limit FROM finance.petty_cash_funds
	UNION ALL
	SELECT 'STOCK_WRITE_DOWN', a.id, w.project_id, a.document_date, a.posting_date, NULL, 'WRITE_DOWN', CASE a.kind WHEN 'WRITE_DOWN' THEN a.amount ELSE -a.amount END
	FROM inventory.stock_adjustments a JOIN inventory.warehouses w ON w.id = a.warehouse_id WHERE a.kind IN ('WRITE_DOWN','WRITE_DOWN_REVERSAL') AND a.status = 'APPROVED'
	UNION ALL
	SELECT 'CLOSING', x.project_id, x.project_id, z.last_day, z.last_day, NULL, x.event, x.amount
	FROM (SELECT ($1::date + interval '1 month' - interval '1 day')::date AS last_day, greatest($1::date, (SELECT max(period) FROM finance.accounting_periods WHERE status = 'CLOSED')) AS upto) z
	CROSS JOIN LATERAL (
	  SELECT p.id AS project_id, 'REVENUE' AS event, r.cumulative_revenue - coalesce((SELECT round(o.previous_poc_pct * c.original_value / 100, 2)
	      FROM finance.opening_balances o JOIN project.client_contracts c ON c.project_id = o.project_id WHERE o.project_id = p.id AND o.status = 'LOCKED'), 0) AS amount
	  FROM project.projects p JOIN LATERAL (SELECT cumulative_revenue FROM finance.revenue_recognitions WHERE project_id = p.id AND period <= z.upto ORDER BY period DESC LIMIT 1) r ON true
	  UNION ALL
	  SELECT o.project_id, 'ONEROUS', sum(o.adjustment) FROM finance.onerous_provisions o JOIN finance.revenue_recognitions r ON r.id = o.recognition_id WHERE o.status = 'APPROVED' AND r.period <= z.upto GROUP BY 1
	  UNION ALL
	  SELECT project_id, 'ECL', sum(provision) FROM finance.ecl_provisions WHERE period = z.upto GROUP BY 1) x
	WHERE $1::date IS NOT NULL`

// deltaSQL เทียบยอดที่ควรมีกับยอดใน JV ที่สร้างไปแล้ว เอกสารที่ถูกยกเลิกไม่มียอดที่ควรมี จึงได้รายการกลับยอดเอง
const deltaSQL = `
	WITH target AS (
	  SELECT source_type, source_id, event, wbs_id, min(project_id::text)::uuid AS project_id, min(document_date) AS document_date, min(posting_date) AS posting_date, sum(amount) AS amount
	  FROM (` + targetSQL + `) t WHERE amount IS NOT NULL GROUP BY 1, 2, 3, 4),
	booked AS (
	  SELECT j.source_type, j.source_id, l.event, l.wbs_id, min(j.project_id::text)::uuid AS project_id, sum(l.debit - l.credit) AS amount
	  FROM finance.jv_lines l JOIN finance.journal_vouchers j ON j.id = l.jv_id WHERE l.leg = 'DEBIT' AND (j.source_type <> 'CLOSING' OR $1::date IS NOT NULL) GROUP BY 1, 2, 3, 4)
	SELECT coalesce(t.source_type, b.source_type), coalesce(t.source_id, b.source_id), coalesce(t.event, b.event), coalesce(t.wbs_id, b.wbs_id), coalesce(t.project_id, b.project_id),
	  coalesce(t.document_date, $2::date)::text, coalesce(t.posting_date, $2::date)::text, coalesce(t.amount, 0) - coalesce(b.amount, 0)
	FROM target t FULL JOIN booked b ON b.source_type = t.source_type AND b.source_id = t.source_id AND b.event = t.event AND coalesce(b.wbs_id, '00000000-0000-0000-0000-000000000000') = coalesce(t.wbs_id, '00000000-0000-0000-0000-000000000000')
	WHERE coalesce(t.amount, 0) <> coalesce(b.amount, 0) ORDER BY 7, 1, 2, 3, 4`

type delta struct {
	SourceType   string
	SourceID     uuid.UUID
	Event        string
	WBSID        *uuid.UUID
	ProjectID    *uuid.UUID
	DocumentDate string
	PostingDate  string
	Amount       decimal.Decimal
}

type source struct {
	Type string
	ID   uuid.UUID
}

// Generate สร้าง JV ของทุกเอกสารที่ยังไม่ลง GL หรือเปลี่ยนไปหลังลงแล้ว รันซ้ำได้โดยไม่เกิดรายการซ้ำ คืนจำนวนใบที่สร้าง
// ผู้เรียกต้องใช้ขอบเขตทุกโครงการ มิฉะนั้นเอกสารที่มองไม่เห็นจะถูกมองว่ายกเลิก
// closing คืองวดที่กำลังปิด หรือค่าว่างในรอบปกติ
func Generate(ctx context.Context, tx pgx.Tx, closing string) (int, error) {
	var all bool
	if err := tx.QueryRow(ctx, `SELECT current_setting('app.all_projects', true) = 'on' FROM pg_advisory_xact_lock($1)`, generateLock).Scan(&all); err != nil {
		return 0, err
	}
	if !all {
		return 0, fmt.Errorf("journal vouchers need the scope of all projects")
	}
	var period *string
	if closing != "" {
		period = &closing
	}
	rows, err := db.List[delta](ctx, tx, deltaSQL, period, db.Today())
	if err != nil {
		return 0, err
	}
	var order []source
	groups := map[source][]delta{}
	for _, d := range rows {
		key := source{d.SourceType, d.SourceID}
		if groups[key] == nil {
			order = append(order, key)
		}
		groups[key] = append(groups[key], d)
	}
	dates := map[string]bool{} // งวดที่ปิดแล้ว
	for _, key := range order {
		if err := insertVoucher(ctx, tx, key, groups[key], closing, dates); err != nil {
			return 0, err
		}
	}
	return len(order), nil
}

func insertVoucher(ctx context.Context, tx pgx.Tx, key source, lines []delta, closing string, closedMonths map[string]bool) error {
	head := lines[0]
	for _, l := range lines {
		if head.ProjectID == nil {
			head.ProjectID = l.ProjectID
		}
	}
	month := head.PostingDate[:7]
	closed, known := closedMonths[month]
	if !known {
		var err error
		if closed, err = finance.Closed(ctx, tx, head.PostingDate); err != nil {
			return err
		}
		closed = closed && (closing == "" || month != closing[:7])
		closedMonths[month] = closed
	}
	if closed { // เอกสารเปลี่ยนหลังปิดงวด ลงผลต่างในงวดปัจจุบัน (FR-5.5)
		head.PostingDate = db.Today()
	}
	docNo, err := db.NextDocNo(ctx, tx, "JV")
	if err != nil {
		return err
	}
	var id uuid.UUID
	if err := tx.QueryRow(ctx, `
		INSERT INTO finance.journal_vouchers (doc_no, jv_unique_id, source_type, source_id, project_id, document_date, posting_date)
		SELECT $1, $2 || ':' || $3::uuid || ':' || count(*) + 1, $2, $3, $4, $5, $6 FROM finance.journal_vouchers WHERE source_type = $2 AND source_id = $3 RETURNING id`,
		docNo, key.Type, key.ID, head.ProjectID, head.DocumentDate, head.PostingDate).Scan(&id); err != nil {
		return err
	}
	b := &pgx.Batch{}
	for _, l := range lines {
		debit, credit := l.Amount, decimal.Zero
		if l.Amount.Sign() < 0 {
			debit, credit = decimal.Zero, l.Amount.Neg()
		}
		const insert = `INSERT INTO finance.jv_lines (jv_id, event, leg, wbs_id, debit, credit) VALUES ($1, $2, $3, $4, $5, $6)`
		b.Queue(insert, id, l.Event, "DEBIT", l.WBSID, debit, credit)
		b.Queue(insert, id, l.Event, "CREDIT", l.WBSID, credit, debit)
	}
	return tx.SendBatch(ctx, b).Close()
}

// batchHour คือเวลาตัดรอบส่ง JV ประจำวันตาม FR-7.1
const batchHour = 23

// BatchKey คืน dedupe key ของรอบล่าสุดที่ถึงเวลาแล้ว
func BatchKey(now time.Time) string {
	return "gl.batch:" + now.In(db.Bangkok).Add(-batchHour*time.Hour).Format(time.DateOnly)
}
