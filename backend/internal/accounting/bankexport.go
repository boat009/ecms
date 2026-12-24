package accounting

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/finance"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/valid"
)

const docBankExport = "BANK_EXPORT"

var errSOD09 = httpx.NewError(http.StatusForbidden, "SOD_09", "ผู้ถือ Token อนุมัติโอนเงินของธนาคารส่งออกหรือดาวน์โหลดไฟล์จ่ายเงินไม่ได้")

// bankStaff บังคับว่าเป็นฝ่ายบัญชีที่ FR-7.2 กำหนด และไม่ถือ Token ธนาคาร (SOD-09)
func bankStaff(ctx context.Context, tx pgx.Tx, u *auth.User) error {
	if !u.HasRole("SENIOR_ACCOUNTANT", "ACCOUNTING_MANAGER") {
		return httpx.ErrForbidden
	}
	var holds bool
	if err := tx.QueryRow(ctx, `SELECT holds_bank_token FROM iam.users WHERE id = $1`, u.ID).Scan(&holds); err != nil {
		return err
	}
	if holds {
		return errSOD09
	}
	return nil
}

type ExportSummary struct {
	ID         uuid.UUID       `json:"id"`
	DocNo      string          `json:"docNo"`
	FileName   string          `json:"fileName"`
	SHA256     string          `json:"sha256"`
	Total      decimal.Decimal `json:"total"`
	Payments   int             `json:"payments"`
	Paid       int             `json:"paid"`
	ExportedBy string          `json:"exportedBy"`
	ExportedAt time.Time       `json:"exportedAt"`
}

const exportSQL = `
	SELECT e.id, e.doc_no, e.file_name, encode(e.sha256, 'hex'), e.total_amount, x.total, x.paid, u.display_name, e.exported_at
	FROM finance.bank_exports e JOIN iam.users u ON u.id = e.exported_by
	CROSS JOIN LATERAL (SELECT count(*) AS total, count(*) FILTER (WHERE status = 'PAID') AS paid FROM finance.ap_payments WHERE bank_export_id = e.id) x`

func (s *Service) ListExports(w http.ResponseWriter, r *http.Request) error {
	return list[ExportSummary](s, w, r, exportSQL+` WHERE iam.can_see_project(NULL) ORDER BY e.exported_at DESC LIMIT 500`)
}

type ExportPayment struct {
	ID        uuid.UUID       `json:"id"`
	DocNo     string          `json:"docNo"`
	Vendor    string          `json:"vendorName"`
	BankCode  string          `json:"bankCode"`
	Last4     string          `json:"accountLast4"`
	Amount    decimal.Decimal `json:"amount"`
	PayOn     string          `json:"payOn"`
	PaidOn    *string         `json:"paidOn"`
	Reference string          `json:"bankReference"`
	Status    string          `json:"status"`
}

type Export struct {
	ExportSummary
	Lines       []ExportPayment `json:"lines"`
	CanDownload bool            `json:"canDownload"`
	CanConfirm  bool            `json:"canConfirm"`
}

func (s *Service) respondExport(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var d Export
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		found, err := db.List[ExportSummary](ctx, tx, exportSQL+` WHERE iam.can_see_project(NULL) AND e.id = $1`, id)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return httpx.ErrNotFound
		}
		d.ExportSummary = found[0]
		if d.Lines, err = db.List[ExportPayment](ctx, tx, `
			SELECT p.id, p.doc_no, v.name, b.bank_code, b.account_no_last4, p.amount, p.pay_on::text, p.paid_on::text, p.bank_reference, p.status
			FROM finance.ap_payments p JOIN procurement.vendors v ON v.id = p.vendor_id JOIN procurement.vendor_bank_accounts b ON b.id = p.bank_account_id WHERE p.bank_export_id = $1 ORDER BY p.doc_no`, id); err != nil {
			return err
		}
		denied := new(httpx.Error)
		if err := bankStaff(ctx, tx, u); err == nil {
			d.CanDownload = true
		} else if !errors.As(err, &denied) {
			return err
		}
		d.CanConfirm = u.HasRole("SENIOR_ACCOUNTANT", "ACCOUNTING_MANAGER") && d.Paid < d.Payments
		return nil
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, status, d)
}

func (s *Service) GetExport(w http.ResponseWriter, r *http.Request) error {
	return get(s.respondExport)(w, r)
}

type transfer struct {
	DocNo, Vendor, Bank, AccountName, AccountNo, PayOn string
	Amount                                             decimal.Decimal
}

// bankFile สร้างไฟล์กลางแบบ CSV UTF-8 เปลี่ยนเฉพาะฟังก์ชันนี้เมื่อได้รูปแบบไฟล์ของธนาคารที่ใช้จริง
func bankFile(list []transfer) ([]byte, error) {
	var out bytes.Buffer
	out.WriteString("\xef\xbb\xbf")
	w := csv.NewWriter(&out)
	rows := [][]string{{"payment_no", "bank_code", "account_no", "account_name", "amount", "pay_on", "vendor_name"}}
	for _, t := range list {
		rows = append(rows, []string{t.DocNo, t.Bank, t.AccountNo, plainCell(t.AccountName), t.Amount.StringFixed(2), t.PayOn, plainCell(t.Vendor)})
	}
	err := w.WriteAll(rows)
	return out.Bytes(), err
}

// plainCell กันไม่ให้ชื่อที่ขึ้นต้นด้วยเครื่องหมายกลายเป็นสูตรเมื่อเปิดไฟล์ใน Excel
func plainCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// CreateExport รวมใบจ่ายที่อนุมัติครบเป็นไฟล์ธนาคาร แล้วล็อกใบเหล่านั้นใน transaction เดียวกัน จึงส่งออกซ้ำไม่ได้ (FR-7.2)
func (s *Service) CreateExport(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		PaymentIDs []uuid.UUID `json:"paymentIds"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if len(in.PaymentIDs) == 0 || len(in.PaymentIDs) > 500 {
		return httpx.Invalid(map[string]string{"paymentIds": "เลือกใบจ่าย 1 ถึง 500 ใบ"})
	}
	slices.SortFunc(in.PaymentIDs, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
	in.PaymentIDs = slices.Compact(in.PaymentIDs)
	ctx := r.Context()
	return s.create(w, r, in, s.respondExport, func(tx pgx.Tx, u *auth.User) (id uuid.UUID, err error) {
		if err := bankStaff(ctx, tx, u); err != nil {
			return id, err
		}
		var lines []transfer
		total := decimal.Zero
		for _, payment := range in.PaymentIDs {
			p, err := lockPayment(ctx, tx, payment)
			if err != nil {
				return id, err
			}
			if slices.Contains([]string{"EXPORTED_LOCKED", "PAID"}, p.Status) {
				return id, httpx.NewError(http.StatusConflict, "ALREADY_EXPORTED", p.DocNo+" ส่งออกไปแล้ว ส่งออกซ้ำไม่ได้เพื่อกันการโอนเงินซ้ำ")
			}
			if p.Status != "APPROVED" {
				return id, httpx.NewError(http.StatusUnprocessableEntity, "NOT_APPROVED", p.DocNo+" ยังอนุมัติไม่ครบ")
			}
			account, name, err := payTo(ctx, tx, p.Vendor)
			if err != nil {
				return id, err
			}
			if account != p.Account {
				return id, httpx.NewError(http.StatusUnprocessableEntity, "BANK_CHANGED", "บัญชีธนาคารของ "+name+" เปลี่ยนไปหลังอนุมัติ "+p.DocNo+" โปรดตรวจสอบกับผู้อนุมัติก่อน")
			}
			t := transfer{DocNo: p.DocNo, Vendor: name, Amount: p.Amount}
			var sealed []byte
			var keyID string
			if err := tx.QueryRow(ctx, `SELECT b.bank_code, b.account_name, b.account_no_enc, b.key_id, p.pay_on::text FROM finance.ap_payments p JOIN procurement.vendor_bank_accounts b ON b.id = p.bank_account_id WHERE p.id = $1`, payment).
				Scan(&t.Bank, &t.AccountName, &sealed, &keyID, &t.PayOn); err != nil {
				return id, err
			}
			if t.AccountNo, err = s.keys.Open(sealed, keyID, p.Vendor.String()); err != nil {
				return id, err
			}
			lines, total = append(lines, t), total.Add(p.Amount)
		}
		slices.SortFunc(lines, func(a, b transfer) int { return strings.Compare(a.DocNo, b.DocNo) })
		file, err := bankFile(lines)
		if err != nil {
			return id, err
		}
		docNo, err := db.NextDocNo(ctx, tx, "BKX")
		if err != nil {
			return id, err
		}
		id = uuid.New()
		sum, key := sha256.Sum256(file), "bank-exports/"+id.String()
		sealed, keyID := s.keys.Seal(string(file), id.String())
		if _, err := tx.Exec(ctx, `INSERT INTO finance.bank_exports (id, doc_no, file_name, object_key, sha256, total_amount, exported_by, key_id) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
			id, docNo, docNo+".csv", key, sum[:], total, u.ID, keyID); err != nil {
			return id, err
		}
		if _, err := tx.Exec(ctx, `UPDATE finance.ap_payments SET status = 'EXPORTED_LOCKED', bank_export_id = $2, version = version + 1 WHERE id = ANY ($1)`, in.PaymentIDs, id); err != nil {
			return id, err
		}
		if err := audit.Write(ctx, tx, u.ID, "EXPORT", docBankExport, id.String(), map[string]any{"doc_no": docNo, "payments": len(lines), "total": total, "sha256": hex.EncodeToString(sum[:])}); err != nil {
			return id, err
		}
		return id, s.files.Put(ctx, key, "application/octet-stream", sealed)
	})
}

// DownloadExport ส่งไฟล์ที่ตรวจ SHA-256 แล้ว และบันทึกทุกครั้งที่มีการดาวน์โหลด
func (s *Service) DownloadExport(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var name, plain string
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		if err := bankStaff(ctx, tx, u); err != nil {
			return err
		}
		var key, keyID string
		var want []byte
		err := tx.QueryRow(ctx, `SELECT file_name, object_key, key_id, sha256 FROM finance.bank_exports WHERE id = $1`, id).Scan(&name, &key, &keyID, &want)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		}
		if err != nil {
			return err
		}
		file, err := s.files.Open(ctx, key)
		if err != nil {
			return err
		}
		defer file.Close()
		sealed, err := io.ReadAll(file)
		if err != nil {
			return err
		}
		if plain, err = s.keys.Open(sealed, keyID, id.String()); err != nil {
			return err
		}
		if sum := sha256.Sum256([]byte(plain)); !bytes.Equal(sum[:], want) {
			return fmt.Errorf("bank export %s does not match its hash", id)
		}
		return audit.Write(ctx, tx, u.ID, "DOWNLOAD", docBankExport, id.String(), map[string]any{"file": name})
	})
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	_, _ = io.WriteString(w, plain) // ส่ง header ไปแล้วจึงตอบ error ไม่ได้
	return nil
}

// ConfirmPaid บันทึกว่าธนาคารโอนสำเร็จ เลือกได้บางใบเพราะธนาคารอาจตีกลับบางรายการ
func (s *Service) ConfirmPaid(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		PaymentIDs []uuid.UUID `json:"paymentIds"`
		PaidOn     string      `json:"paidOn"`
		Reference  string      `json:"reference"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	f := valid.Fields{}
	f.Check(len(in.PaymentIDs) > 0, "paymentIds", "เลือกใบจ่ายที่ธนาคารโอนแล้ว")
	f.Check(valid.Date(in.PaidOn) && in.PaidOn <= db.Today(), "paidOn", messageNotFuture)
	checkNote(f, &in.Reference, "reference")
	if err := f.Err(); err != nil {
		return err
	}
	ctx := r.Context()
	return s.change(w, r, s.respondExport, func(tx pgx.Tx, u *auth.User, id uuid.UUID) error {
		if !u.HasRole("SENIOR_ACCOUNTANT", "ACCOUNTING_MANAGER") {
			return httpx.ErrForbidden
		}
		var docNo, exported string
		err := tx.QueryRow(ctx, `SELECT doc_no, (exported_at AT TIME ZONE 'Asia/Bangkok')::date::text FROM finance.bank_exports WHERE id = $1 FOR UPDATE`, id).Scan(&docNo, &exported)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		}
		if err != nil {
			return err
		}
		if in.PaidOn < exported {
			return httpx.Invalid(map[string]string{"paidOn": "ต้องไม่ก่อนวันที่ส่งออกไฟล์"})
		}
		posting, err := finance.PostingDate(ctx, tx, in.PaidOn)
		if err != nil {
			return err
		}
		slices.SortFunc(in.PaymentIDs, func(a, b uuid.UUID) int { return bytes.Compare(a[:], b[:]) })
		ids := slices.Compact(in.PaymentIDs)
		tag, err := tx.Exec(ctx, `
			UPDATE finance.ap_payments SET status = 'PAID', paid_on = $3, posting_date = $4, paid_by = $5, bank_reference = $6, version = version + 1
			WHERE bank_export_id = $1 AND id = ANY ($2) AND status = 'EXPORTED_LOCKED'`, id, ids, in.PaidOn, posting, u.ID, in.Reference)
		if err != nil {
			return err
		}
		if int(tag.RowsAffected()) != len(ids) {
			return httpx.ErrConflict
		}
		return audit.Write(ctx, tx, u.ID, "CONFIRM_PAID", docBankExport, id.String(), map[string]any{"doc_no": docNo, "payments": ids, "paid_on": in.PaidOn, "reference": in.Reference})
	})
}
