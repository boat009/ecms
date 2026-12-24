package finance

import (
	"context"

	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/platform/db"
)

// PostingDate คืนวันที่ลงบัญชีของเอกสาร (FR-5.5): วันที่เอกสารถ้างวดนั้นยังเปิด หรือวันนี้ถ้างวดนั้นปิดแล้ว
// งวดที่ยังไม่มีแถวใน accounting_periods ถือว่าเปิดอยู่
func PostingDate(ctx context.Context, tx pgx.Tx, documentDate string) (string, error) {
	var closed bool
	err := tx.QueryRow(ctx, `
		SELECT EXISTS (SELECT 1 FROM finance.accounting_periods WHERE period = date_trunc('month', $1::date)::date AND status = 'CLOSED')`, documentDate).Scan(&closed)
	if closed {
		return db.Today(), err
	}
	return documentDate, err
}
