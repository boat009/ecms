package approval

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
)

// SplitWindow คือจุดเริ่มของช่วงเวลาที่รวมยอดเอกสารย้อนหลังตามกฎ Anti-Splitting (SRS 6.2 ข้อ 3) ใช้ต่อในคำสั่ง SQL
const SplitWindow = `now() - make_interval(days => (SELECT (value #>> '{}')::int FROM core.system_control_parameters WHERE key = 'anti_split_window_days'))`

// SplitRoute คืนยอดที่ใช้เลือกเส้นทาง split เป็นจริงเมื่อยอดรวมทำให้เส้นทางอนุมัติต่างจากยอดของใบนี้ใบเดียว
func SplitRoute(ctx context.Context, tx pgx.Tx, docType, variant string, amount, others decimal.Decimal) (routed decimal.Decimal, split bool, err error) {
	alone, _, err := findRule(ctx, tx, docType, variant, amount)
	if err != nil {
		return amount, false, err
	}
	combined, _, err := findRule(ctx, tx, docType, variant, amount.Add(others))
	if err != nil || alone == combined {
		return amount, false, err
	}
	var mode string
	if err := tx.QueryRow(ctx, `SELECT value #>> '{}' FROM core.system_control_parameters WHERE key = 'anti_split_mode'`).Scan(&mode); err != nil {
		return amount, false, err
	}
	if mode == "AUTO_ESCALATE" {
		return amount.Add(others), true, nil
	}
	return amount, true, nil
}

// LogSplit บันทึกเหตุการณ์ให้ผู้ตรวจสอบภายในตรวจทาน
func LogSplit(ctx context.Context, tx pgx.Tx, docType string, id uuid.UUID, docNo string, project *uuid.UUID, amount, routed decimal.Decimal, user uuid.UUID) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO core.control_exceptions (exception_type, doc_type, doc_id, project_id, reviewer_role, detail, raised_by)
		VALUES ('ANTI_SPLIT', $1, $2, $3, 'INTERNAL_AUDIT', $4, $5)`, docType, id, project,
		map[string]any{"doc_no": docNo, "amount": amount, "routed_amount": routed}, user)
	return err
}
