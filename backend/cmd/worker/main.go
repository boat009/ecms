// Command worker ทำงานเบื้องหลังจากคิวใน PostgreSQL และตั้งงานตามเวลา
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/accounting"
	"ecms/backend/internal/approval"
	"ecms/backend/internal/gl"
	"ecms/backend/internal/integration"
	"ecms/backend/internal/inventory"
	"ecms/backend/internal/oversight"
	"ecms/backend/internal/platform/blob"
	"ecms/backend/internal/platform/config"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/jobs"
	"ecms/backend/internal/procurement"
	"ecms/backend/internal/project"
)

const (
	pollEvery = 2 * time.Second
	slaEvery  = 5 * time.Minute
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, nil)))
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx); err != nil {
		slog.Error("worker stopped", "error", err)
		os.Exit(1)
	}
}

func run(ctx context.Context) error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := cfg.CheckAuditStore(); err != nil {
		return err
	}
	copies, err := blob.OpenArchive(cfg.AuditStore, oversight.AuditKeepYears)
	if err != nil {
		return fmt.Errorf("audit copies: %w", err)
	}
	d, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer d.Pool.Close()

	approvals := approval.NewService(d)
	w := jobs.NewWorker(d)
	w.Handle("approval.sla", func(ctx context.Context, _ []byte) error {
		n, err := approvals.ProcessSLA(ctx)
		if n > 0 {
			slog.Info("approvals escalated", "count", n)
		}
		return err
	})
	stock := inventory.NewService(d, approvals)
	w.Handle("stock.release", func(ctx context.Context, _ []byte) error {
		n, err := stock.ReleaseExpired(ctx)
		if n > 0 {
			slog.Info("stock reservations released", "count", n)
		}
		return err
	})
	w.Handle("equipment.rent", func(ctx context.Context, _ []byte) error {
		n, err := stock.AccrueRent(ctx)
		if n > 0 {
			slog.Info("equipment rent accrued", "count", n)
		}
		return err
	})
	purchasing := procurement.NewService(d, approvals, cfg.DataKeys, nil)
	w.Handle("stock.reorder", func(ctx context.Context, _ []byte) error {
		docNo, err := purchasing.DraftReorders(ctx)
		if docNo != "" {
			slog.Info("replenishment drafted", "doc_no", docNo)
		}
		return err
	})
	contracts := project.NewService(d, approvals)
	w.Handle("guarantee.remind", func(ctx context.Context, _ []byte) error {
		n, err := contracts.RemindGuarantees(ctx)
		if n > 0 {
			slog.Info("guarantee reminders sent", "count", n)
		}
		return err
	})
	files, err := blob.Open(cfg.Storage)
	if err != nil {
		return err
	}
	books := accounting.NewService(d, approvals, files, cfg.DataKeys, cfg.External.ETax)
	w.Handle(accounting.JobETax, func(ctx context.Context, payload []byte) error {
		var in struct{ Submission uuid.UUID }
		if err := json.Unmarshal(payload, &in); err != nil {
			return err
		}
		return books.SubmitETax(ctx, in.Submission)
	})
	ledger := gl.NewService(d, cfg.External.ERP)
	w.Handle(gl.JobBatch, func(ctx context.Context, _ []byte) error { return ledger.RunDaily(ctx) })
	w.Handle(gl.JobSend, func(ctx context.Context, payload []byte) error {
		var in struct{ Batch uuid.UUID }
		if err := json.Unmarshal(payload, &in); err != nil {
			return err
		}
		return ledger.Send(ctx, in.Batch)
	})
	feeds := integration.NewService(d, cfg.DataKeys, cfg.External)
	w.Handle(integration.JobHR, func(ctx context.Context, _ []byte) error { return feeds.Pull(ctx) })
	watch := oversight.NewService(d)
	w.Handle(oversight.JobQuarter, func(ctx context.Context, _ []byte) error { return watch.OpenQuarter(ctx) })
	w.Handle(oversight.JobAudit, func(ctx context.Context, _ []byte) error { return watch.CheckAudit(ctx, copies) })
	w.Handle(oversight.JobPhotos, func(ctx context.Context, _ []byte) error {
		n, err := watch.PurgePhotos(ctx, files)
		if n > 0 {
			slog.Info("expired photos deleted", "count", n)
		}
		return err
	})

	slog.Info("worker started", "env", cfg.Env)
	tick := time.NewTicker(pollEvery)
	defer tick.Stop()
	for {
		if err := schedule(ctx, d, time.Now().UTC()); err != nil && ctx.Err() == nil {
			slog.Error("schedule jobs", "error", err)
		}
		for {
			found, err := w.RunOne(ctx)
			if err != nil && ctx.Err() == nil {
				slog.Error("run job", "error", err)
			}
			if !found || err != nil {
				break
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
	}
}

// schedule เพิ่มงานตามเวลา โดยใช้ช่วงเวลาเป็น dedupe key จึงได้งานละหนึ่งครั้งต่อช่วง
func schedule(ctx context.Context, d *db.DB, now time.Time) error {
	return d.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		if err := jobs.Enqueue(ctx, tx, "approval.sla", "approval.sla:"+now.Truncate(slaEvery).Format(time.RFC3339), nil); err != nil {
			return err
		}
		hour := now.Truncate(time.Hour).Format(time.RFC3339)
		if err := jobs.Enqueue(ctx, tx, "stock.release", "stock.release:"+hour, nil); err != nil {
			return err
		}
		if err := jobs.Enqueue(ctx, tx, "stock.reorder", "stock.reorder:"+hour, nil); err != nil {
			return err
		}
		if err := jobs.Enqueue(ctx, tx, "equipment.rent", "equipment.rent:"+hour, nil); err != nil {
			return err
		}
		if err := jobs.Enqueue(ctx, tx, "guarantee.remind", "guarantee.remind:"+hour, nil); err != nil {
			return err
		}
		if err := jobs.Enqueue(ctx, tx, gl.JobBatch, gl.BatchKey(now), nil); err != nil {
			return err
		}
		if err := jobs.Enqueue(ctx, tx, integration.JobHR, integration.JobHR+":"+now.In(db.Bangkok).Format(time.DateOnly), nil); err != nil {
			return err
		}
		if err := jobs.Enqueue(ctx, tx, oversight.JobQuarter, oversight.QuarterKey(now), nil); err != nil {
			return err
		}
		if err := jobs.Enqueue(ctx, tx, oversight.JobPhotos, oversight.JobPhotos+":"+now.In(db.Bangkok).Format(time.DateOnly), nil); err != nil {
			return err
		}
		return jobs.Enqueue(ctx, tx, oversight.JobAudit, oversight.JobAudit+":"+now.Format(time.DateOnly), nil)
	})
}
