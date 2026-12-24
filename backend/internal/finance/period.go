package finance

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/platform/db"
)

// periodLock คือ advisory lock ที่กันการลงบัญชีชนกับการปิดงวด
const periodLock = 550

// PostingDate คืนวันที่ลงบัญชีของเอกสาร (FR-5.5): วันที่เอกสารถ้างวดนั้นยังเปิด หรือวันนี้ถ้างวดนั้นปิดแล้ว
// งวดปัจจุบันเปิดเสมอเพราะปิดได้เฉพาะเดือนที่ผ่านไปแล้ว
func PostingDate(ctx context.Context, tx pgx.Tx, documentDate string) (string, error) {
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock_shared($1)`, periodLock); err != nil {
		return "", err
	}
	closed, err := Closed(ctx, tx, documentDate)
	if closed {
		return db.Today(), err
	}
	return documentDate, err
}

// LockPeriods รอให้เอกสารที่กำลังลงบัญชีเสร็จก่อน และกันเอกสารใหม่จนจบ transaction ที่ปิดหรือเปิดงวด
func LockPeriods(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock($1)`, periodLock)
	return err
}

// Closed บอกว่างวดของวันที่นี้ปิดแล้วหรือไม่ เดือนที่ไม่มีแถวและเก่ากว่างวดที่ปิดแล้วถือว่าปิดไปด้วย
func Closed(ctx context.Context, tx pgx.Tx, date string) (closed bool, err error) {
	err = tx.QueryRow(ctx, `
		SELECT coalesce((SELECT status = 'CLOSED' FROM finance.accounting_periods WHERE period = x.period),
		  EXISTS (SELECT 1 FROM finance.accounting_periods WHERE period > x.period AND status = 'CLOSED'))
		FROM (SELECT date_trunc('month', $1::date)::date AS period) x`, date).Scan(&closed)
	return closed, err
}

// PeriodEnd คืนวันแรกของเดือนถัดจากงวด ใช้เทียบแบบ posting_date < PeriodEnd
func PeriodEnd(period string) string {
	t, _ := time.Parse(time.DateOnly, period) // ผู้เรียกตรวจรูปแบบแล้วด้วย ValidPeriod
	return t.AddDate(0, 1, 0).Format(time.DateOnly)
}

// ValidPeriod บอกว่าเป็นวันที่ 1 ของเดือนที่ไม่เกินเดือนปัจจุบัน
func ValidPeriod(period string) bool {
	t, err := time.Parse(time.DateOnly, period)
	return err == nil && t.Day() == 1 && period <= db.Today()
}
