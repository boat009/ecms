// Package jobs คือคิวงานใน PostgreSQL งานถูกเพิ่มใน transaction เดียวกับข้อมูล จึงไม่มีงานหายหรืองานเกิน
package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/platform/db"
)

type Handler func(ctx context.Context, payload []byte) error

type Worker struct {
	db         *db.DB
	handlers   map[string]Handler
	RetryAfter time.Duration
}

func NewWorker(d *db.DB) *Worker {
	return &Worker{db: d, handlers: map[string]Handler{}, RetryAfter: 15 * time.Minute} // FR-7.1
}

func (w *Worker) Handle(kind string, h Handler) { w.handlers[kind] = h }

// Enqueue เพิ่มงาน dedupeKey ซ้ำจะไม่เกิดงานใหม่ จึงให้ worker หลายเครื่องสั่งงานตามเวลาพร้อมกันได้
func Enqueue(ctx context.Context, tx pgx.Tx, kind, dedupeKey string, payload any) error {
	if payload == nil {
		payload = struct{}{}
	}
	_, err := tx.Exec(ctx, `
		INSERT INTO core.jobs (kind, dedupe_key, payload) VALUES ($1, nullif($2, ''), $3) ON CONFLICT (dedupe_key) DO NOTHING`, kind, dedupeKey, payload)
	return err
}

// RunOne ทำงานที่ถึงเวลาหนึ่งงาน คืน false เมื่อไม่มีงาน
//
// แถวงานถูกล็อกไว้ตลอดการทำงาน ถ้า process ตายกลางคัน งานกลับเข้าคิวเอง handler จึงต้องทำซ้ำได้อย่างปลอดภัย
func (w *Worker) RunOne(ctx context.Context) (bool, error) {
	found := false
	err := w.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		var id int64
		var kind string
		var payload []byte
		var attempts int
		err := tx.QueryRow(ctx, `
			SELECT id, kind, payload, attempts + 1 FROM core.jobs
			WHERE status = 'READY' AND run_at <= now() ORDER BY run_at, id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&id, &kind, &payload, &attempts)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		found = true

		runErr := w.run(ctx, kind, payload)
		if runErr == nil {
			_, err = tx.Exec(ctx, `UPDATE core.jobs SET status = 'DONE', attempts = $2, last_error = NULL, finished_at = now() WHERE id = $1`, id, attempts)
			return err
		}
		slog.Error("job failed", "id", id, "kind", kind, "attempt", attempts, "error", runErr)
		_, err = tx.Exec(ctx, `
			UPDATE core.jobs SET attempts = $2, last_error = $3, run_at = now() + $4::interval,
			  status = CASE WHEN $2 >= max_attempts THEN 'DEAD' ELSE 'READY' END, finished_at = CASE WHEN $2 >= max_attempts THEN now() END
			WHERE id = $1`, id, attempts, runErr.Error(), w.RetryAfter)
		return err
	})
	return found, err
}

func (w *Worker) run(ctx context.Context, kind string, payload []byte) (err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("panic: %v", p)
		}
	}()
	h := w.handlers[kind]
	if h == nil {
		return fmt.Errorf("no handler for job kind %q", kind)
	}
	return h(ctx, payload)
}
