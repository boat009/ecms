// Package seed ใส่ข้อมูลสมมติสำหรับเครื่องพัฒนาและการทดสอบ
package seed

import (
	"context"
	"database/sql"
	_ "embed"
	"errors"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/platform/audit"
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

// FirstAdmin สร้างผู้ดูแลระบบคนแรกของ Production ซึ่งหลังจากนั้นสร้างผู้ใช้อื่นจากหน้าเว็บ ใช้ไม่ได้เมื่อมีผู้ดูแลระบบอยู่แล้ว
func FirstAdmin(ctx context.Context, db *sql.DB, name, email, subject string) error {
	if name == "" || email == "" || subject == "" {
		return errors.New("name, email and SSO subject are required")
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `LOCK TABLE iam.user_roles IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return err
	}
	var exists bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM iam.user_roles WHERE role_code = 'SYSTEM_ADMIN')`).Scan(&exists); err != nil {
		return err
	}
	if exists {
		return errors.New("a system administrator already exists, add more from the web")
	}
	if _, err := tx.ExecContext(ctx, `
		WITH u AS (INSERT INTO iam.users (display_name, email, oidc_subject) VALUES ($1, $2, $3) RETURNING id),
		g AS (INSERT INTO iam.user_roles (user_id, role_code, granted_by) SELECT id, 'SYSTEM_ADMIN', $4 FROM u)
		INSERT INTO core.audit_log (actor_id, action, entity_type, entity_id, detail) SELECT $4, 'CREATE', 'USER', id::text, '{"first_admin": true}' FROM u`,
		name, email, subject, audit.SystemUser); err != nil {
		return err
	}
	return tx.Commit()
}
