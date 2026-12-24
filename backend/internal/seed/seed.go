// Package seed ใส่ข้อมูลสมมติสำหรับเครื่องพัฒนาและการทดสอบ
package seed

import (
	"context"
	"database/sql"
	_ "embed"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/platform/crypt"
	"ecms/backend/internal/site"
)

//go:embed dev.sql
var devSQL string

//go:embed demo.sql
var demoSQL string

func Dev(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, devSQL)
	return err
}

// Wages ใส่อัตราค่าจ้างต่อชั่วโมงสมมติให้คนงานใน Dev ต้องเข้ารหัสด้วยกุญแจของ API จึงอยู่ใน dev.sql ไม่ได้
func Wages(ctx context.Context, db *sql.DB, keys *crypt.Keyring) error {
	for worker, rate := range map[string]int64{
		"90000000-0000-0000-0000-000000000001": 75,
		"90000000-0000-0000-0000-000000000002": 60,
		"90000000-0000-0000-0000-000000000003": 450,
	} {
		sealed, keyID := site.SealRate(keys, uuid.MustParse(worker), decimal.NewFromInt(rate))
		if _, err := db.ExecContext(ctx, `INSERT INTO site.wage_rates (worker_id, hourly_rate_enc, key_id, effective_from) VALUES ($1, $2, $3, '2026-01-01')`, worker, sealed, keyID); err != nil {
			return err
		}
	}
	return nil
}

// Demo เพิ่มเอกสารที่รออนุมัติต่อจาก Dev
func Demo(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, demoSQL)
	return err
}
