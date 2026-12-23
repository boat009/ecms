// Package seed ใส่ข้อมูลสมมติสำหรับเครื่องพัฒนาและการทดสอบ
package seed

import (
	"context"
	"database/sql"
	_ "embed"
)

//go:embed dev.sql
var devSQL string

func Dev(ctx context.Context, db *sql.DB) error {
	_, err := db.ExecContext(ctx, devSQL)
	return err
}
