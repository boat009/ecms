package procurement

import (
	"context"
	"errors"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/valid"
)

const docVendor = "VENDOR"

type VendorSummary struct {
	ID          uuid.UUID `json:"id"`
	Code        string    `json:"code"`
	Name        string    `json:"name"`
	TaxID       string    `json:"taxId"`
	BranchNo    string    `json:"branchNo"`
	VendorType  string    `json:"vendorType"`
	CreditDays  int       `json:"creditDays"`
	Status      string    `json:"status"`
	RequestedBy *string   `json:"requestedBy"`
}

type BankAccount struct {
	ID          uuid.UUID `json:"-"`
	BankCode    string    `json:"bankCode"`
	AccountName string    `json:"accountName"`
	Last4       string    `json:"last4"`
	Status      string    `json:"status"`
	ChangedBy   string    `json:"changedBy"`
	ChangedAt   time.Time `json:"changedAt"`
	changerID   uuid.UUID
	sealed      []byte
	keyID       string
	AccountNo   *string `json:"accountNo"`
}

type Vendor struct {
	VendorSummary
	Version       int                 `json:"version"`
	CanEdit       bool                `json:"canEdit"`
	CanSubmit     bool                `json:"canSubmit"`
	CanChangeBank bool                `json:"canChangeBank"`
	BankAccounts  []BankAccount       `json:"bankAccounts"`
	Route         *approval.RouteView `json:"route"`
}

const vendorSQL = `
	SELECT v.id, v.code, v.name, v.tax_id, v.branch_no, v.vendor_type, v.credit_days, v.status, u.display_name
	FROM procurement.vendors v LEFT JOIN iam.users u ON u.id = v.requested_by`

// vendorScope: Senior Buyer ไม่มีสิทธิ์อ่านทะเบียน จึงเห็นเฉพาะคำขอของตนเอง (SRS 4.1 หมายเหตุ 7)
const vendorScope = ` WHERE ($1 OR v.requested_by = $2)`

func seesVendors(u *auth.User) bool { return u.Can("vendor", "READ") || u.Can("vendor", "CREATE") }

func (s *Service) ListVendors(w http.ResponseWriter, r *http.Request) error {
	u := auth.Current(r.Context())
	if !seesVendors(u) {
		return httpx.ErrForbidden
	}
	var out []VendorSummary
	err := s.db.InTx(r.Context(), u.Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[VendorSummary](r.Context(), tx, vendorSQL+vendorScope+` ORDER BY v.code`, u.Can("vendor", "READ"), u.ID)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

func (s *Service) GetVendor(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondVendor(w, r, http.StatusOK, id)
}

func (s *Service) respondVendor(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	if !seesVendors(u) {
		return httpx.ErrForbidden
	}
	v := &Vendor{BankAccounts: []BankAccount{}}
	var creator uuid.UUID
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		found, err := db.List[VendorSummary](ctx, tx, vendorSQL+vendorScope+` AND v.id = $3`, u.Can("vendor", "READ"), u.ID, id)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return httpx.ErrNotFound
		}
		v.VendorSummary = found[0]
		if err := tx.QueryRow(ctx, `SELECT version, created_by FROM procurement.vendors WHERE id = $1`, id).Scan(&v.Version, &creator); err != nil {
			return err
		}
		if !u.Can("vendor", "READ") {
			return nil
		}
		rows, err := tx.Query(ctx, `
			SELECT b.id, b.bank_code, b.account_name, b.account_no_last4, b.status, c.display_name, b.changed_at, b.changed_by, b.account_no_enc, b.key_id
			FROM procurement.vendor_bank_accounts b JOIN iam.users c ON c.id = b.changed_by WHERE b.vendor_id = $1 ORDER BY b.changed_at DESC, b.id`, id)
		if err != nil {
			return err
		}
		var b BankAccount
		if _, err := pgx.ForEachRow(rows, []any{&b.ID, &b.BankCode, &b.AccountName, &b.Last4, &b.Status, &b.ChangedBy, &b.ChangedAt, &b.changerID, &b.sealed, &b.keyID}, func() error {
			v.BankAccounts = append(v.BankAccounts, b)
			return nil
		}); err != nil {
			return err
		}
		v.Route, err = approval.LatestRoute(ctx, tx, docVendor, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	for i := range v.BankAccounts {
		b := &v.BankAccounts[i]
		// เลขเต็มแสดงเฉพาะผู้ที่กำลังแก้ฉบับร่างของตนเอง และผู้อนุมัติที่ถึงคิวตรวจ คนอื่นเห็น 4 ตัวท้าย
		if b.changerID == u.ID && editable(b.Status) || b.Status == "PENDING_APPROVAL" && v.Route != nil && v.Route.CanDecide {
			no, err := s.keys.Open(b.sealed, b.keyID, id.String())
			if err != nil {
				return err
			}
			b.AccountNo = &no
		}
	}
	if u.Can("vendor", "UPDATE") {
		switch v.Status {
		case "REQUESTED", "ACTIVE", "ON_HOLD_BANK":
			v.CanEdit = true
		case "DRAFT", "RETURNED":
			v.CanEdit = creator == u.ID
			v.CanSubmit = v.CanEdit
		}
		pending := v.Route != nil && v.Route.Status == "PENDING"
		v.CanChangeBank = (v.Status == "ACTIVE" || v.Status == "ON_HOLD_BANK") && !pending
	}
	return httpx.JSON(w, status, v)
}

type BankInput struct {
	BankCode    string `json:"bankCode"`
	AccountName string `json:"accountName"`
	AccountNo   string `json:"accountNo"`
}

type VendorInput struct {
	Name       string     `json:"name"`
	TaxID      string     `json:"taxId"`
	BranchNo   string     `json:"branchNo"`
	VendorType string     `json:"vendorType"`
	CreditDays int        `json:"creditDays"`
	Bank       *BankInput `json:"bank"`
	Version    int        `json:"version"`
}

var (
	branchNo  = regexp.MustCompile(`^[0-9]{5}$`)
	accountNo = regexp.MustCompile(`^[0-9]{10,15}$`)
	bankCodes = map[string]bool{"BBL": true, "KBANK": true, "KTB": true, "TTB": true, "SCB": true, "BAY": true, "KKP": true, "CIMBT": true, "TISCO": true,
		"UOBT": true, "LHFG": true, "ICBCT": true, "GSB": true, "BAAC": true, "GHB": true, "ISBT": true}
)

func (b *BankInput) check(f valid.Fields) {
	b.AccountNo = strings.NewReplacer("-", "", " ", "").Replace(b.AccountNo)
	f.Check(bankCodes[b.BankCode], "bank.bankCode", "โปรดเลือกธนาคาร")
	f.Text(&b.AccountName, "bank.accountName", "โปรดระบุชื่อบัญชี")
	f.Check(accountNo.MatchString(b.AccountNo), "bank.accountNo", "กรอกตัวเลข 10 ถึง 15 หลัก")
}

func (in *VendorInput) validate() error {
	f := valid.Fields{}
	f.Text(&in.Name, "name", "โปรดระบุชื่อคู่ค้า")
	f.Check(valid.TaxID(in.TaxID), "taxId", "ต้องเป็นตัวเลข 13 หลัก")
	f.Check(branchNo.MatchString(in.BranchNo), "branchNo", "ต้องเป็นตัวเลข 5 หลัก สำนักงานใหญ่ใช้ 00000")
	f.Check(in.VendorType == "SUPPLIER" || in.VendorType == "SUBCONTRACTOR" || in.VendorType == "BOTH", "vendorType", "โปรดเลือกประเภท")
	f.Check(in.CreditDays >= 0 && in.CreditDays <= 365, "creditDays", "ต้องอยู่ระหว่าง 0 ถึง 365 วัน")
	if in.Bank != nil {
		in.Bank.check(f)
	}
	return f.Err()
}

func duplicateVendor(err error) error {
	if db.Violates(err, "vendors_no_duplicate") {
		return httpx.Invalid(map[string]string{"taxId": "มีคู่ค้าที่ใช้เลขประจำตัวผู้เสียภาษีและสาขานี้แล้ว"})
	}
	return err
}

// CreateVendor: Procurement Admin สร้างฉบับร่างพร้อมบัญชีธนาคาร ส่วน Senior Buyer ส่งได้เฉพาะคำขอเปิดคู่ค้า
func (s *Service) CreateVendor(w http.ResponseWriter, r *http.Request) error {
	var in VendorInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	status, requester := "DRAFT", (*uuid.UUID)(nil)
	if !u.Can("vendor", "UPDATE") {
		if in.Bank != nil {
			return errSOD03
		}
		status, requester = "REQUESTED", &u.ID
	}
	if err := in.validate(); err != nil {
		return err
	}
	var id uuid.UUID
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (id uuid.UUID, err error) {
			code, err := db.NextDocNo(ctx, tx, "V")
			if err != nil {
				return id, err
			}
			if err := tx.QueryRow(ctx, `
				INSERT INTO procurement.vendors (code, name, tax_id, branch_no, vendor_type, credit_days, status, requested_by, created_by)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`,
				code, in.Name, in.TaxID, in.BranchNo, in.VendorType, in.CreditDays, status, requester, u.ID).Scan(&id); err != nil {
				return id, duplicateVendor(err)
			}
			if in.Bank != nil {
				if err := s.saveBank(ctx, tx, id, u.ID, *in.Bank, "DRAFT"); err != nil {
					return id, err
				}
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docVendor, id.String(), map[string]any{"code": code, "name": in.Name, "status": status})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondVendor(w, r, http.StatusCreated, id)
}

var errSOD03 = httpx.NewError(http.StatusForbidden, "SOD_03", "เฉพาะธุรการจัดซื้อที่บันทึกบัญชีธนาคารของคู่ค้าได้")

// saveBank เขียนทับบัญชีฉบับร่างหรือที่ถูกส่งกลับ ถ้าไม่มีจึงเพิ่มแถวใหม่
func (s *Service) saveBank(ctx context.Context, tx pgx.Tx, vendor, user uuid.UUID, in BankInput, status string) error {
	sealed, keyID := s.keys.Seal(in.AccountNo, vendor.String())
	_, err := tx.Exec(ctx, `
		INSERT INTO procurement.vendor_bank_accounts (vendor_id, bank_code, account_name, account_no_enc, account_no_last4, key_id, status, changed_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
		ON CONFLICT (vendor_id) WHERE status IN ('DRAFT','PENDING_APPROVAL','RETURNED') DO UPDATE SET
		  bank_code = excluded.bank_code, account_name = excluded.account_name, account_no_enc = excluded.account_no_enc, account_no_last4 = excluded.account_no_last4,
		  key_id = excluded.key_id, status = excluded.status, changed_by = excluded.changed_by, changed_at = now()`,
		vendor, in.BankCode, in.AccountName, sealed, in.AccountNo[len(in.AccountNo)-4:], keyID, status, user)
	if err != nil {
		return err
	}
	return audit.Write(ctx, tx, user, "SET_BANK_ACCOUNT", docVendor, vendor.String(),
		map[string]any{"bank_code": in.BankCode, "account_name": in.AccountName, "last4": in.AccountNo[len(in.AccountNo)-4:]})
}

type lockedVendor struct {
	Code, Name, TaxID, Branch, Status string
	Creator                           uuid.UUID
}

func lockVendor(ctx context.Context, tx pgx.Tx, id uuid.UUID, version int) (lockedVendor, error) {
	var v lockedVendor
	var current int
	err := tx.QueryRow(ctx, `SELECT code, name, tax_id, branch_no, status, created_by, version FROM procurement.vendors WHERE id = $1 FOR UPDATE`, id).
		Scan(&v.Code, &v.Name, &v.TaxID, &v.Branch, &v.Status, &v.Creator, &current)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return v, httpx.ErrNotFound
	case err != nil:
		return v, err
	case current != version:
		return v, httpx.ErrConflict
	}
	return v, nil
}

// UpdateVendor แก้ข้อมูลทั่วไป บัญชีธนาคารแก้ที่นี่ได้เฉพาะคู่ค้าที่ยังไม่เคยอนุมัติ
func (s *Service) UpdateVendor(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in VendorInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		v, err := lockVendor(ctx, tx, id, in.Version)
		if err != nil {
			return err
		}
		status, creator := v.Status, v.Creator
		switch v.Status {
		case "REQUESTED": // ธุรการจัดซื้อรับคำขอของ Buyer มาทำต่อ จึงเป็นผู้จัดทำเอกสาร
			status, creator = "DRAFT", u.ID
		case "DRAFT", "RETURNED":
			if v.Creator != u.ID {
				return httpx.ErrForbidden
			}
		case "ACTIVE", "ON_HOLD_BANK":
			f := valid.Fields{}
			f.Check(in.TaxID == v.TaxID, "taxId", "เปลี่ยนเลขผู้เสียภาษีของคู่ค้าที่อนุมัติแล้วไม่ได้ โปรดเปิดคู่ค้าใหม่")
			f.Check(in.BranchNo == v.Branch, "branchNo", "เปลี่ยนสาขาของคู่ค้าที่อนุมัติแล้วไม่ได้ โปรดเปิดคู่ค้าใหม่")
			f.Check(in.Bank == nil, "bank.accountNo", "การแก้บัญชีธนาคารต้องส่งอนุมัติแยกต่างหาก")
			if err := f.Err(); err != nil {
				return err
			}
		default:
			return httpx.ErrConflict
		}
		if _, err := tx.Exec(ctx, `
			UPDATE procurement.vendors SET name = $2, tax_id = $3, branch_no = $4, vendor_type = $5, credit_days = $6, status = $7, created_by = $8, version = version + 1 WHERE id = $1`,
			id, in.Name, in.TaxID, in.BranchNo, in.VendorType, in.CreditDays, status, creator); err != nil {
			return duplicateVendor(err)
		}
		if in.Bank != nil {
			if err := s.saveBank(ctx, tx, id, u.ID, *in.Bank, "DRAFT"); err != nil {
				return err
			}
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docVendor, id.String(),
			map[string]any{"old_name": v.Name, "name": in.Name, "tax_id": in.TaxID, "branch_no": in.BranchNo, "vendor_type": in.VendorType, "credit_days": in.CreditDays})
	})
	if err != nil {
		return err
	}
	return s.respondVendor(w, r, http.StatusOK, id)
}

func (s *Service) SubmitVendor(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		v, err := lockVendor(ctx, tx, id, version)
		if err != nil {
			return err
		}
		if !editable(v.Status) {
			return httpx.ErrConflict
		}
		if v.Creator != u.ID {
			return httpx.ErrForbidden
		}
		tag, err := tx.Exec(ctx, `UPDATE procurement.vendor_bank_accounts SET status = 'PENDING_APPROVAL' WHERE vendor_id = $1 AND status IN ('DRAFT','RETURNED')`, id)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.Invalid(map[string]string{"bank.accountNo": "ต้องบันทึกบัญชีธนาคารก่อนส่งอนุมัติ"})
		}
		if _, err := tx.Exec(ctx, `UPDATE procurement.vendors SET status = 'PENDING_APPROVAL', version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		return s.submitVendor(ctx, tx, id, u.ID, v.Code, "เปิดคู่ค้าใหม่ "+v.Name)
	})
	if err != nil {
		return err
	}
	return s.respondVendor(w, r, http.StatusOK, id)
}

func (s *Service) submitVendor(ctx context.Context, tx pgx.Tx, id, user uuid.UUID, code, title string) error {
	return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docVendor, DocID: id, DocNo: code, Title: title, Variant: "ANY", CreatedBy: user})
}

// ChangeBank เปลี่ยนบัญชีของคู่ค้าที่ใช้งานอยู่ บันทึกแล้วคู่ค้าเป็น On Hold และส่งอนุมัติทันที (FR-3.1)
func (s *Service) ChangeBank(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Bank    BankInput `json:"bank"`
		Version int       `json:"version"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	f := valid.Fields{}
	in.Bank.check(f)
	if err := f.Err(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		v, err := lockVendor(ctx, tx, id, in.Version)
		if err != nil {
			return err
		}
		var pending bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM procurement.vendor_bank_accounts WHERE vendor_id = $1 AND status = 'PENDING_APPROVAL')`, id).Scan(&pending); err != nil {
			return err
		}
		if pending || v.Status != "ACTIVE" && v.Status != "ON_HOLD_BANK" {
			return httpx.ErrConflict
		}
		if err := s.saveBank(ctx, tx, id, u.ID, in.Bank, "PENDING_APPROVAL"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE procurement.vendors SET status = 'ON_HOLD_BANK', version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		return s.submitVendor(ctx, tx, id, u.ID, v.Code, "แก้บัญชีธนาคารของ "+v.Name)
	})
	if err != nil {
		return err
	}
	return s.respondVendor(w, r, http.StatusOK, id)
}

func (s *Service) onVendorDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, _ uuid.UUID) error {
	account := outcome
	if outcome == approval.Approved {
		account = "ACTIVE"
		if _, err := tx.Exec(ctx, `UPDATE procurement.vendor_bank_accounts SET status = 'SUPERSEDED' WHERE vendor_id = $1 AND status = 'ACTIVE'`, id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE procurement.vendor_bank_accounts SET status = $2 WHERE vendor_id = $1 AND status = 'PENDING_APPROVAL'`, id, account); err != nil {
		return err
	}
	// คำขอแก้บัญชีที่ไม่อนุมัติ กลับไปใช้บัญชีเดิมที่เคยตรวจแล้ว ส่วนที่ส่งกลับแก้ไขยังพักการจ่ายเงินไว้
	_, err := tx.Exec(ctx, `
		UPDATE procurement.vendors SET version = version + 1, status = CASE
		  WHEN $2 = 'APPROVED' THEN 'ACTIVE'
		  WHEN status = 'ON_HOLD_BANK' THEN CASE $2 WHEN 'REJECTED' THEN 'ACTIVE' ELSE status END
		  ELSE $2 END WHERE id = $1`, id, outcome)
	return err
}
