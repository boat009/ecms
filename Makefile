OWNER_URL ?= postgres://postgres:dev@localhost:5432/ecms?sslmode=disable
APP_URL   ?= postgres://ecms_api:dev@localhost:5432/ecms?sslmode=disable
TEST_URL  ?= postgres://postgres:dev@localhost:5432/postgres?sslmode=disable
# กุญแจเข้ารหัสสำหรับเครื่องพัฒนาเท่านั้น
DEV_DATA_KEYS = dev:ZWNtcy1kZXYta2V5LW5vdC1mb3ItcHJvZHVjdGlvbiE=
DEV_ENV    = APP_ENV=development DEV_LOGIN=true PUBLIC_URL=http://localhost:5173 DATABASE_URL="$(APP_URL)" DATA_KEYS="$(DEV_DATA_KEYS)" STORAGE_DIR="$(CURDIR)/.data/uploads" AUDIT_STORAGE_DIR="$(CURDIR)/.data/audit"

.PHONY: setup api worker web mobile mobile-test test lint erd

# เปิดฐานข้อมูล สร้างตาราง และใส่ข้อมูลตัวอย่าง (ครั้งแรกเท่านั้น)
setup:
	docker compose up -d --wait db
	cd backend && MIGRATE_DATABASE_URL="$(OWNER_URL)" go run ./cmd/migrate up
	docker compose exec -T db psql -U postgres -d ecms < deploy/dev-roles.sql
	cd backend && APP_ENV=development DATA_KEYS="$(DEV_DATA_KEYS)" MIGRATE_DATABASE_URL="$(OWNER_URL)" go run ./cmd/migrate seed-dev
	cd frontend && npm ci

api:
	cd backend && $(DEV_ENV) go run ./cmd/api
worker:
	cd backend && $(DEV_ENV) go run ./cmd/worker
web:
	cd frontend && npm run dev

# แอปหน้างานบน Android emulator ต้องเปิด make api ไว้
mobile:
	cd mobile && flutter run --dart-define=API_URL=http://10.0.2.2:8080 --dart-define=DEV_LOGIN=true
# ต้องเปิด make api ไว้ เทสต์สร้างเอกสารในฐานข้อมูลเครื่องพัฒนา
mobile-test:
	cd mobile && flutter analyze
	cd mobile && TEST_API_URL=http://localhost:8080 flutter test -j 1

test:
	cd backend && TEST_DATABASE_URL="$(TEST_URL)" go test -race ./...
	cd frontend && npm test
lint:
	cd backend && go vet ./... && gofmt -l .
	cd frontend && npm run lint && npx tsc --noEmit

# สร้าง docs/er ใหม่จากฐานข้อมูลที่ migrate แล้ว
erd:
	cd backend && DATABASE_URL="$(OWNER_URL)" go run ./cmd/erd -out ../docs/er
