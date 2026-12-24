// Package integration รับข้อมูลพนักงานจากระบบ HR (FR-7.3) และสรุปสถานะการเชื่อมต่อภายนอก
package integration

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/config"
	"ecms/backend/internal/platform/crypt"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/notify"
	"ecms/backend/internal/platform/valid"
	"ecms/backend/internal/site"
)

const (
	JobHR = "hr.pull"

	docEmployee  = "EMPLOYEE"
	maxEvent     = 64 << 10
	signatureAge = 5 * time.Minute
	linkEvents   = "/integrations"

	kindLabor  = "LABOR"
	kindStaff  = "STAFF"
	active     = "ACTIVE"
	terminated = "TERMINATED"
)

type Service struct {
	db       *db.DB
	keys     *crypt.Keyring
	external config.External
}

func NewService(d *db.DB, keys *crypt.Keyring, external config.External) *Service {
	return &Service{db: d, keys: keys, external: external}
}

// Employee คือข้อมูลหนึ่งคนจาก HR พนักงานรายชั่วโมงใช้ชนิด LABOR และมีอัตราค่าจ้าง ผู้ใช้ระบบใช้ชนิด STAFF
type Employee struct {
	EventID       string           `json:"eventId"`
	EmployeeID    string           `json:"employeeId"`
	Name          string           `json:"name"`
	Kind          string           `json:"kind"`
	Status        string           `json:"status"`
	HourlyRate    *decimal.Decimal `json:"hourlyRate"`
	EffectiveFrom string           `json:"effectiveFrom"`
}

func (e *Employee) check() string {
	e.EmployeeID, e.Name = strings.TrimSpace(e.EmployeeID), strings.TrimSpace(e.Name)
	switch {
	case e.EmployeeID == "" || len(e.EmployeeID) > 50:
		return "ไม่มีรหัสพนักงาน"
	case e.Name == "" || len(e.Name) > 400:
		return "ไม่มีชื่อพนักงาน"
	case e.Kind != kindLabor && e.Kind != kindStaff:
		return "kind ต้องเป็น LABOR หรือ STAFF"
	case e.Status != active && e.Status != terminated:
		return "status ต้องเป็น ACTIVE หรือ TERMINATED"
	case e.HourlyRate != nil && e.Kind != kindLabor:
		return "มีอัตราค่าจ้างได้เฉพาะ LABOR"
	case e.HourlyRate != nil && (e.HourlyRate.Sign() <= 0 || !valid.Decimal(*e.HourlyRate, 2)):
		return "อัตราค่าจ้างไม่ถูกต้อง"
	case e.HourlyRate != nil && !valid.Date(e.EffectiveFrom):
		return "ไม่มีวันที่เริ่มใช้อัตราค่าจ้าง"
	}
	return ""
}

// apply ปรับข้อมูลพนักงานที่ตรวจแล้ว คืน false เมื่อไม่มีอะไรเปลี่ยน
func (s *Service) apply(ctx context.Context, tx pgx.Tx, e Employee) (changed bool, err error) {
	if e.Kind == kindLabor {
		if changed, err = s.applyWorker(ctx, tx, e); err != nil {
			return changed, err
		}
	}
	if e.Status != terminated {
		return changed, nil // ไม่คืนสิทธิ์ผู้ใช้ให้เอง ผู้ดูแลระบบต้องเปิดบัญชีและตั้งบทบาทใหม่
	}
	left, err := terminate(ctx, tx, e.EmployeeID)
	return changed || left, err
}

func (s *Service) applyWorker(ctx context.Context, tx pgx.Tx, e Employee) (changed bool, err error) {
	var id uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO site.workers (employee_id, display_name, kind, status) VALUES ($1, $2, 'LABOR', $3)
		ON CONFLICT (employee_id) DO UPDATE SET display_name = excluded.display_name, status = excluded.status, synced_at = now()
		WHERE (workers.display_name, workers.status) IS DISTINCT FROM (excluded.display_name, excluded.status) RETURNING id`, e.EmployeeID, e.Name, e.Status).Scan(&id)
	changed = err == nil
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(ctx, `SELECT id FROM site.workers WHERE employee_id = $1`, e.EmployeeID).Scan(&id)
	}
	if err != nil {
		return changed, err
	}
	if e.HourlyRate != nil {
		var sealed []byte
		var keyID string
		err := tx.QueryRow(ctx, `SELECT hourly_rate_enc, key_id FROM site.wage_rates WHERE worker_id = $1 AND effective_from = $2`, id, e.EffectiveFrom).Scan(&sealed, &keyID)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return changed, err
		}
		if err == nil {
			plain, err := s.keys.Open(sealed, keyID, id.String())
			if err != nil {
				return changed, err
			}
			if old, err := decimal.NewFromString(plain); err == nil && old.Equal(*e.HourlyRate) {
				return changed, nil
			}
		}
		changed = true
		sealed, keyID = site.SealRate(s.keys, id, *e.HourlyRate)
		if _, err := tx.Exec(ctx, `
			INSERT INTO site.wage_rates (worker_id, effective_from, hourly_rate_enc, key_id) VALUES ($1, $2, $3, $4)
			ON CONFLICT (worker_id, effective_from) DO UPDATE SET hourly_rate_enc = excluded.hourly_rate_enc, key_id = excluded.key_id`, id, e.EffectiveFrom, sealed, keyID); err != nil {
			return changed, err
		}
	}
	if !changed {
		return false, nil
	}
	return true, audit.Write(ctx, tx, audit.SystemUser, "HR_SYNC", docEmployee, e.EmployeeID, map[string]any{"status": e.Status, "rate_effective_from": e.EffectiveFrom}) // ไม่บันทึกอัตราค่าจ้าง
}

// terminate ระงับบัญชีผู้ใช้และยกเลิกสิทธิ์อนุมัติทันที
func terminate(ctx context.Context, tx pgx.Tx, employeeID string) (bool, error) {
	var user uuid.UUID
	var name string
	err := tx.QueryRow(ctx, `UPDATE iam.users SET status = 'TERMINATED', terminated_at = now(), updated_at = now(), version = version + 1 WHERE employee_id = $1 AND status <> 'TERMINATED' AND NOT is_system RETURNING id, display_name`, employeeID).Scan(&user, &name)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE iam.sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, user); err != nil {
		return false, err
	}
	stuck, err := approval.Withdraw(ctx, tx, user, audit.SystemUser, "Approver terminated")
	if err != nil {
		return false, err
	}
	title := "ระงับบัญชีของ " + name + " แล้ว เพราะพ้นสภาพพนักงาน"
	if len(stuck) > 0 {
		title += fmt.Sprintf(" มีเอกสารรออนุมัติ %d ฉบับที่ไม่มีผู้แทน: %s", len(stuck), strings.Join(stuck[:min(len(stuck), 5)], ", "))
	}
	if err := notify.Role(ctx, tx, "SYSTEM_ADMIN", "USER_TERMINATED", title, "/settings/approvers"); err != nil {
		return false, err
	}
	return true, audit.Write(ctx, tx, audit.SystemUser, "TERMINATE", "USER", user.String(), map[string]any{"employee_id": employeeID, "without_stand_in": stuck})
}

// record เก็บข้อมูลที่ได้รับ เข้ารหัสไว้เพราะมีอัตราค่าจ้าง
func (s *Service) record(ctx context.Context, tx pgx.Tx, externalID, channel, employeeID string, payload []byte, reason string) error {
	sealed, keyID := s.keys.Seal(string(payload), externalID)
	_, err := tx.Exec(ctx, `
		INSERT INTO integration.hr_events (external_id, channel, employee_id, payload_enc, key_id, status, error, applied_at)
		VALUES ($1, $2, nullif($3, ''), $4, $5, CASE $6 WHEN '' THEN 'APPLIED' ELSE 'REJECTED' END, nullif($6, ''), CASE $6 WHEN '' THEN now() END)`, externalID, channel, employeeID, sealed, keyID, reason)
	return err
}

func (s *Service) signed(r *http.Request, body []byte, now time.Time) bool {
	stamp := r.Header.Get("X-HR-Timestamp")
	seconds, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || now.Sub(time.Unix(seconds, 0)).Abs() > signatureAge {
		return false
	}
	mac := hmac.New(sha256.New, []byte(s.external.HRWebhookSecret))
	mac.Write([]byte(stamp + "."))
	mac.Write(body)
	got, err := hex.DecodeString(strings.TrimPrefix(r.Header.Get("X-HR-Signature"), "sha256="))
	return err == nil && hmac.Equal(got, mac.Sum(nil))
}

// Webhook รับการเปลี่ยนแปลงทันทีที่เกิดใน HR ลายเซ็นคือ HMAC-SHA256 ของ "<timestamp>.<body>"
func (s *Service) Webhook(w http.ResponseWriter, r *http.Request) error {
	if s.external.HRWebhookSecret == "" {
		return httpx.ErrNotFound
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxEvent))
	if err != nil {
		return httpx.NewError(http.StatusRequestEntityTooLarge, "TOO_LARGE", "ข้อมูลใหญ่เกิน 64 KB")
	}
	if !s.signed(r, body, time.Now()) {
		return httpx.NewError(http.StatusUnauthorized, "BAD_SIGNATURE", "ลายเซ็นไม่ถูกต้องหรือหมดอายุ")
	}
	var e Employee
	reason := ""
	if err := json.Unmarshal(body, &e); err != nil {
		reason = "โครงสร้างข้อมูลไม่ถูกต้อง"
	} else {
		reason = e.check()
	}
	externalID := "webhook:" + e.EventID
	if e.EventID == "" || len(e.EventID) > 100 {
		sum := sha256.Sum256(body)
		externalID, reason = "invalid:"+hex.EncodeToString(sum[:]), "ไม่มี eventId"
	}
	ctx := r.Context()
	err = s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		if err := lockFeed(ctx, tx); err != nil {
			return err
		}
		var earlier *string
		err := tx.QueryRow(ctx, `SELECT error FROM integration.hr_events WHERE external_id = $1`, externalID).Scan(&earlier)
		if err == nil { // ส่งซ้ำได้คำตอบเดิม
			reason = ""
			if earlier != nil {
				reason = *earlier
			}
			return nil
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		if reason == "" {
			if _, err := s.apply(ctx, tx, e); err != nil {
				return err
			}
		} else if err := notify.Role(ctx, tx, "SYSTEM_ADMIN", "HR_REJECTED", "ข้อมูลจาก HR ไม่ผ่านการตรวจ: "+reason, linkEvents); err != nil {
			return err
		}
		return s.record(ctx, tx, externalID, "WEBHOOK", e.EmployeeID, body, reason)
	})
	if err != nil {
		return err
	}
	if reason != "" {
		return httpx.NewError(http.StatusUnprocessableEntity, "REJECTED", reason)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func lockFeed(ctx context.Context, tx pgx.Tx) error {
	_, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(720)`)
	return err
}

// Pull อ่านรายชื่อพนักงานทั้งหมดวันละครั้ง ปรับเฉพาะคนที่ข้อมูลเปลี่ยน คนที่ไม่อยู่ในรายชื่อไม่ถือว่าลาออก
func (s *Service) Pull(ctx context.Context) error {
	if !s.external.HR.Configured() {
		return nil
	}
	var in struct {
		Employees []json.RawMessage `json:"employees"`
	}
	err := s.external.HR.Call(ctx, http.MethodGet, "", nil, &in)
	if err == nil && len(in.Employees) == 0 {
		err = errors.New("HR returned no employees")
	}
	if err != nil {
		return errors.Join(err, s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
			return notify.Role(ctx, tx, "SYSTEM_ADMIN", "HR_FAILED", "ดึงข้อมูลพนักงานจาก HR ไม่สำเร็จ ระบบจะลองใหม่ใน 15 นาที", linkEvents)
		}))
	}
	return s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		if err := lockFeed(ctx, tx); err != nil {
			return err
		}
		rejected := 0
		for _, raw := range in.Employees {
			var e Employee
			reason := ""
			if err := json.Unmarshal(raw, &e); err != nil {
				reason = "โครงสร้างข้อมูลไม่ถูกต้อง"
			} else {
				reason = e.check()
			}
			sum := sha256.Sum256(raw)
			externalID := "batch:" + db.Today() + ":" + hex.EncodeToString(sum[:])
			var seen bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM integration.hr_events WHERE external_id = $1)`, externalID).Scan(&seen); err != nil {
				return err
			}
			if seen {
				continue
			}
			if reason == "" {
				if changed, err := s.apply(ctx, tx, e); err != nil {
					return err
				} else if !changed {
					continue
				}
			} else {
				rejected++
			}
			if err := s.record(ctx, tx, externalID, "DAILY_BATCH", e.EmployeeID, raw, reason); err != nil {
				return err
			}
		}
		if rejected == 0 {
			return nil
		}
		return notify.Role(ctx, tx, "SYSTEM_ADMIN", "HR_REJECTED", fmt.Sprintf("ข้อมูลพนักงานจาก HR ไม่ผ่านการตรวจ %d รายการ", rejected), linkEvents)
	})
}

// ---- หน้าสถานะการเชื่อมต่อ

type System struct {
	Code      string `json:"code"`
	Connected bool   `json:"connected"`
}

type Event struct {
	ID         uuid.UUID `json:"id"`
	Channel    string    `json:"channel"`
	EmployeeID *string   `json:"employeeId"`
	Status     string    `json:"status"`
	Error      *string   `json:"error"`
	ReceivedAt time.Time `json:"receivedAt"`
}

type FailedJob struct {
	ID        int64     `json:"id"`
	Kind      string    `json:"kind"`
	Attempts  int       `json:"attempts"`
	Status    string    `json:"status"`
	NextRunAt time.Time `json:"nextRunAt"`
}

type Status struct {
	Systems []System    `json:"systems"`
	Events  []Event     `json:"events"`
	Jobs    []FailedJob `json:"jobs"`
}

// Get แสดงระบบที่ตั้งค่าแล้ว เหตุการณ์จาก HR และงานเบื้องหลังที่ล้มเหลว ไม่แสดงข้อมูลพนักงานหรือค่าจ้าง
func (s *Service) Get(w http.ResponseWriter, r *http.Request) error {
	x := s.external
	out := Status{Systems: []System{{"ERP", x.ERP.Configured()}, {"ETAX", x.ETax.Configured()}, {"HR_WEBHOOK", x.HRWebhookSecret != ""}, {"HR_BATCH", x.HR.Configured()}}}
	ctx := r.Context()
	if err := s.db.InTx(ctx, auth.Current(ctx).Scope, func(tx pgx.Tx) (err error) {
		if out.Events, err = db.List[Event](ctx, tx, `SELECT id, channel, employee_id, status, error, received_at FROM integration.hr_events ORDER BY received_at DESC LIMIT 200`); err != nil {
			return err
		}
		out.Jobs, err = db.List[FailedJob](ctx, tx, `SELECT id, kind, attempts, status, run_at FROM core.jobs WHERE status <> 'DONE' AND attempts > 0 ORDER BY id DESC LIMIT 100`)
		return err
	}); err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}
