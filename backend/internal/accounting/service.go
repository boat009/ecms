// Package accounting ดูแลเอกสารของโมดูล 5: เจ้าหนี้ จ่ายเงิน วางบิล เงินสดย่อย รับรู้รายได้ ปิดงวด และยอดยกมา
// สูตรและกติกาวันที่ลงบัญชีอยู่ในแพ็กเกจ finance ซึ่งโมดูลอื่นเรียกใช้ได้โดยไม่วนกลับมาที่นี่
package accounting

import (
	"net/http"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/blob"
	"ecms/backend/internal/platform/crypt"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/remote"
	"ecms/backend/internal/platform/valid"
)

const (
	docInvoice       = "AP_INVOICE"
	docMatch         = "MATCH_EXCEPTION"
	docPayment       = "AP_PAYMENT"
	docBilling       = "AR_BILLING"
	docPettyCash     = "PETTY_CASH"
	docFund          = "PETTY_CASH_FUND"
	docProvision     = "ONEROUS_PROVISION"
	docReopen        = "PERIOD_REOPEN"
	docPeriod        = "ACCOUNTING_PERIOD"
	docOpening       = "OPENING_BALANCE"
	maxNote          = 500
	messageMoney     = "จำนวนเงินต้องมากกว่า 0 และมีทศนิยมไม่เกิน 2 ตำแหน่ง"
	messageNotFuture = "ต้องเป็นวันที่ไม่เกินวันนี้"
)

var errPeriodClosed = httpx.NewError(http.StatusUnprocessableEntity, "PERIOD_CLOSED", "งวดบัญชีของรายการนี้ปิดแล้ว")

type Service struct {
	db        *db.DB
	approvals *approval.Service
	files     blob.Store
	keys      *crypt.Keyring
	etax      remote.Endpoint
}

func NewService(d *db.DB, a *approval.Service, files blob.Store, keys *crypt.Keyring, etax remote.Endpoint) *Service {
	s := &Service{db: d, approvals: a, files: files, keys: keys, etax: etax}
	a.Handle(docMatch, s.onMatchDecided)
	a.Handle(docPayment, s.onPaymentDecided)
	a.Handle(docBilling, s.onBillingDecided)
	a.Handle(docPettyCash, s.onVoucherDecided)
	a.Handle(docProvision, s.onProvisionDecided)
	a.Handle(docReopen, s.onReopenDecided)
	a.Handle(docOpening, s.onOpeningDecided)
	return s
}

// header คือช่องที่เอกสารทุกชนิดใช้ตรวจก่อนแก้หรือส่งอนุมัติ
type header struct {
	Creator uuid.UUID
	Status  string
	Version int
}

func draftStatus(status string) bool { return slices.Contains([]string{"DRAFT", "RETURNED"}, status) }

// editable ให้เฉพาะผู้จัดทำแก้ฉบับร่างที่ยังเป็นรุ่นล่าสุด
func (h header) editable(u *auth.User, version int) error {
	if h.Creator != u.ID {
		return httpx.ErrForbidden
	}
	if h.Version != version || !draftStatus(h.Status) {
		return httpx.ErrConflict
	}
	return nil
}

func list[T any](s *Service, w http.ResponseWriter, r *http.Request, query string, args ...any) error {
	var out []T
	err := s.db.InTx(r.Context(), auth.Current(r.Context()).Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[T](r.Context(), tx, query, args...)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

type responder func(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error

// get ตอบรายละเอียดเอกสารตาม id ใน path
func get(respond responder) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, err := httpx.PathID(r, "id")
		if err != nil {
			return err
		}
		return respond(w, r, http.StatusOK, id)
	}
}

// create สร้างเอกสารหนึ่งครั้งต่อ Idempotency-Key แล้วตอบเอกสารที่สร้าง
func (s *Service) create(w http.ResponseWriter, r *http.Request, input any, respond responder, insert func(tx pgx.Tx, u *auth.User) (uuid.UUID, error)) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var id uuid.UUID
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, input, func() (uuid.UUID, error) { return insert(tx, u) })
		return err
	})
	if err != nil {
		return err
	}
	return respond(w, r, http.StatusCreated, id)
}

// change แก้เอกสารตาม id ใน path แล้วตอบเอกสารล่าสุด
func (s *Service) change(w http.ResponseWriter, r *http.Request, respond responder, apply func(tx pgx.Tx, u *auth.User, id uuid.UUID) error) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	u := auth.Current(r.Context())
	if err := s.db.InTx(r.Context(), u.Scope, func(tx pgx.Tx) error { return apply(tx, u, id) }); err != nil {
		return err
	}
	return respond(w, r, http.StatusOK, id)
}

// command คือคำสั่งที่ส่งเฉพาะเลขรุ่น เช่น ส่งอนุมัติ
func (s *Service) command(w http.ResponseWriter, r *http.Request, respond responder, apply func(tx pgx.Tx, u *auth.User, id uuid.UUID, version int) error) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	u := auth.Current(r.Context())
	if err := s.db.InTx(r.Context(), u.Scope, func(tx pgx.Tx) error { return apply(tx, u, id, version) }); err != nil {
		return err
	}
	return respond(w, r, http.StatusOK, id)
}

// ReasonInput คือคำสั่งที่ต้องมีเหตุผล
type ReasonInput struct {
	Reason  string `json:"reason"`
	Version int    `json:"version"`
}

func readReason(w http.ResponseWriter, r *http.Request) (in ReasonInput, err error) {
	if err = httpx.Decode(w, r, &in); err != nil {
		return in, err
	}
	f := valid.Fields{}
	f.Text(&in.Reason, "reason", "โปรดระบุเหตุผล")
	return in, f.Err()
}

func checkNote(f valid.Fields, note *string, field string) {
	*note = strings.TrimSpace(*note)
	f.Check(len([]rune(*note)) <= maxNote, field, "ข้อความยาวเกิน 500 ตัวอักษร")
}
