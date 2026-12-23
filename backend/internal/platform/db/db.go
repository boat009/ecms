// Package db เปิด connection pool และครอบทุกคำสั่งด้วย transaction ที่ตั้งขอบเขตโครงการให้ Row-Level Security
package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Scope คือโครงการที่ transaction มองเห็น ค่าว่างแปลว่าไม่เห็นโครงการใดเลย
type Scope struct {
	AllProjects bool
	ProjectIDs  []uuid.UUID
}

var SystemScope = Scope{AllProjects: true}

type DB struct {
	Pool *pgxpool.Pool
}

func Open(ctx context.Context, url string) (*DB, error) {
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		return nil, err
	}
	d := &DB{Pool: pool}
	if err := d.requireRLS(ctx); err != nil {
		pool.Close()
		return nil, err
	}
	return d, nil
}

// requireRLS กันการตั้งค่าผิดที่ทำให้ RLS ไม่ทำงาน เช่น ต่อด้วย superuser หรือเจ้าของตาราง
func (d *DB) requireRLS(ctx context.Context) error {
	var active bool
	if err := d.Pool.QueryRow(ctx, `SELECT row_security_active('project.projects')`).Scan(&active); err != nil {
		return fmt.Errorf("check row-level security: %w", err)
	}
	if !active {
		return errors.New("database user bypasses row-level security, connect with a login that is a member of ecms_app")
	}
	return nil
}

func (d *DB) InTx(ctx context.Context, scope Scope, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, d.Pool, func(tx pgx.Tx) error {
		all := "off"
		if scope.AllProjects {
			all = "on"
		}
		ids := make([]string, len(scope.ProjectIDs))
		for i, id := range scope.ProjectIDs {
			ids[i] = id.String()
		}
		if _, err := tx.Exec(ctx, `SELECT set_config('app.all_projects', $1, true), set_config('app.project_ids', $2, true)`,
			all, strings.Join(ids, ",")); err != nil {
			return err
		}
		return fn(tx)
	})
}

// Violates บอกว่า error มาจาก constraint ชื่อนี้หรือไม่
func Violates(err error, constraint string) bool {
	var pg *pgconn.PgError
	return errors.As(err, &pg) && pg.ConstraintName == constraint
}

// Bangkok ใช้กำหนดวันที่และปีของเอกสาร ไทยไม่มีเวลาออมแสง
var Bangkok = time.FixedZone("ICT", 7*60*60)

// NextDocNo ออกเลขเอกสารแบบไม่กระโดด เพราะแถว sequence ถูกล็อกจนจบ transaction
func NextDocNo(ctx context.Context, tx pgx.Tx, prefix string) (string, error) {
	year := time.Now().In(Bangkok).Year()
	var n int
	err := tx.QueryRow(ctx, `
		INSERT INTO core.document_sequences (prefix, year, last_no) VALUES ($1, $2, 1)
		ON CONFLICT (prefix, year) DO UPDATE SET last_no = core.document_sequences.last_no + 1
		RETURNING last_no`, prefix, year).Scan(&n)
	return fmt.Sprintf("%s-%d-%05d", prefix, year, n), err
}
