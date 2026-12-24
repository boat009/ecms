// Command migrate ปรับ schema ของฐานข้อมูล ใส่ข้อมูลตัวอย่างสำหรับเครื่องพัฒนาเมื่อสั่ง seed-dev
// และสร้างผู้ดูแลระบบคนแรกเมื่อสั่ง first-admin
package main

import (
	"context"
	"database/sql"
	"fmt"
	"log"
	"os"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"ecms/backend/internal/platform/crypt"
	"ecms/backend/internal/seed"
	"ecms/backend/migrations"
)

func main() {
	if err := run(context.Background(), os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, args []string) error {
	firstAdmin := len(args) == 4 && args[0] == "first-admin"
	if len(args) != 1 && !firstAdmin {
		return fmt.Errorf("usage: migrate up|down|status|seed-dev|first-admin <name> <email> <sso-subject>")
	}
	url := os.Getenv("MIGRATE_DATABASE_URL")
	if url == "" {
		return fmt.Errorf("MIGRATE_DATABASE_URL is required")
	}
	db, err := sql.Open("pgx", url)
	if err != nil {
		return err
	}
	defer db.Close()
	if firstAdmin {
		return seed.FirstAdmin(ctx, db, args[1], args[2], args[3])
	}

	if args[0] == "seed-dev" {
		if os.Getenv("APP_ENV") != "development" {
			return fmt.Errorf("seed-dev runs only with APP_ENV=development")
		}
		keys, err := crypt.ParseKeys(os.Getenv("DATA_KEYS"))
		if err != nil {
			return fmt.Errorf("DATA_KEYS: %w", err)
		}
		if err := seed.Dev(ctx, db); err != nil {
			return err
		}
		if err := seed.Wages(ctx, db, keys); err != nil {
			return err
		}
		return seed.Demo(ctx, db)
	}

	goose.SetBaseFS(migrations.FS)
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	return goose.RunContext(ctx, args[0], db, ".")
}
