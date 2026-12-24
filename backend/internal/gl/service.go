// Package gl สร้างใบสำคัญบัญชี (JV) จากเอกสารที่ลงบัญชีแล้ว จัดชุดส่ง ERP และกระทบยอด (FR-7.1)
package gl

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"
	"github.com/xuri/excelize/v2"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/jobs"
	"ecms/backend/internal/platform/notify"
	"ecms/backend/internal/platform/remote"
	"ecms/backend/internal/platform/valid"
)

const (
	docBatch   = "GL_BATCH"
	docMapping = "COA_MAPPING"
	maxTries   = 5 // เท่ากับ max_attempts ของคิวงาน

	JobBatch = "gl.batch"
	JobSend  = "gl.send"
)

type Service struct {
	db  *db.DB
	erp remote.Endpoint
}

func NewService(d *db.DB, erp remote.Endpoint) *Service { return &Service{db: d, erp: erp} }

// ---- จัดชุดและส่ง

// createBatch สร้าง JV ที่ค้าง แล้วรวมใบที่มีรหัสบัญชีครบเป็นหนึ่งชุด คืน uuid.Nil เมื่อไม่มีอะไรให้ส่ง
func (s *Service) createBatch(ctx context.Context, tx pgx.Tx, by uuid.UUID) (id uuid.UUID, err error) {
	if _, err := Generate(ctx, tx, ""); err != nil {
		return id, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE finance.jv_lines l SET account_code = m.account_code FROM finance.coa_mappings m, finance.journal_vouchers j
		WHERE m.event = l.event AND m.leg = l.leg AND j.id = l.jv_id AND j.batch_id IS NULL AND l.account_code IS DISTINCT FROM m.account_code`); err != nil {
		return id, err
	}
	type total struct {
		Ready  int
		Amount decimal.Decimal
	}
	const ready = `j.batch_id IS NULL AND NOT EXISTS (SELECT 1 FROM finance.jv_lines x WHERE x.jv_id = j.id AND x.account_code IS NULL)`
	var t total
	if err := tx.QueryRow(ctx, `SELECT count(DISTINCT j.id), coalesce(sum(l.debit), 0) FROM finance.journal_vouchers j JOIN finance.jv_lines l ON l.jv_id = j.id WHERE `+ready).Scan(&t.Ready, &t.Amount); err != nil {
		return id, err
	}
	if t.Ready == 0 {
		return id, nil
	}
	docNo, err := db.NextDocNo(ctx, tx, "GLB")
	if err != nil {
		return id, err
	}
	if err := tx.QueryRow(ctx, `INSERT INTO integration.gl_batches (doc_no, batch_date, triggered_by, total_debit, total_credit) VALUES ($1, $2, $3, $4, $4) RETURNING id`, docNo, db.Today(), by, t.Amount).Scan(&id); err != nil {
		return id, err
	}
	if _, err := tx.Exec(ctx, `UPDATE finance.journal_vouchers j SET batch_id = $1 WHERE `+ready, id); err != nil {
		return id, err
	}
	if s.erp.Configured() {
		if err := jobs.Enqueue(ctx, tx, JobSend, "", batchJob{id}); err != nil {
			return id, err
		}
	}
	return id, audit.Write(ctx, tx, by, "CREATE", docBatch, id.String(), map[string]any{"doc_no": docNo, "vouchers": t.Ready, "total": t.Amount})
}

type batchJob struct {
	Batch uuid.UUID `json:"batch"`
}

// RunDaily จัดชุดของรอบ 23:00 น. และเตือนฝ่ายบัญชีเมื่อมี JV ที่ยังไม่มีรหัสบัญชี
func (s *Service) RunDaily(ctx context.Context) error {
	return s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		if _, err := s.createBatch(ctx, tx, audit.SystemUser); err != nil {
			return err
		}
		var left int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM finance.journal_vouchers WHERE batch_id IS NULL`).Scan(&left); err != nil || left == 0 {
			return err
		}
		return notify.Role(ctx, tx, "ACCOUNTING_MANAGER", "COA_MISSING", fmt.Sprintf("ใบสำคัญบัญชี %d ใบยังส่งไม่ได้ เพราะยังไม่กำหนดรหัสบัญชี", left), "/gl/accounts")
	})
}

type line struct {
	Account string          `json:"accountCode"`
	Project *string         `json:"projectCode"`
	WBS     *string         `json:"wbsCode"`
	Text    string          `json:"description"`
	Debit   decimal.Decimal `json:"debit"`
	Credit  decimal.Decimal `json:"credit"`
}

type voucher struct {
	Key          string `json:"jvUniqueId"`
	DocNo        string `json:"voucherNo"`
	SourceType   string `json:"sourceType"`
	DocumentDate string `json:"documentDate"`
	PostingDate  string `json:"postingDate"`
	Lines        []line `json:"lines"`
}

type erpRequest struct {
	BatchNo     string          `json:"batchNo"`
	BatchDate   string          `json:"batchDate"`
	TotalDebit  decimal.Decimal `json:"totalDebit"`
	TotalCredit decimal.Decimal `json:"totalCredit"`
	Vouchers    []voucher       `json:"vouchers"`
}

// erpResponse ต้องยืนยันครบทุก jvUniqueId รวมใบที่ ERP เคยรับไปแล้ว
type erpResponse struct {
	TotalDebit  decimal.Decimal `json:"totalDebit"`
	TotalCredit decimal.Decimal `json:"totalCredit"`
	Vouchers    []struct {
		Key       string `json:"jvUniqueId"`
		Reference string `json:"reference"`
	} `json:"vouchers"`
}

type lockedBatch struct {
	ID     uuid.UUID
	Status string
	Tries  int
	erpRequest
}

func lockBatch(ctx context.Context, tx pgx.Tx, id uuid.UUID) (b lockedBatch, err error) {
	b.ID = id
	err = tx.QueryRow(ctx, `SELECT status, tries, doc_no, batch_date::text, total_debit, total_credit FROM integration.gl_batches WHERE id = $1 FOR UPDATE`, id).
		Scan(&b.Status, &b.Tries, &b.BatchNo, &b.BatchDate, &b.TotalDebit, &b.TotalCredit)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, httpx.ErrNotFound
	}
	return b, err
}

func vouchers(ctx context.Context, tx pgx.Tx, batch uuid.UUID) ([]voucher, error) {
	rows, err := tx.Query(ctx, `
		SELECT j.jv_unique_id, j.doc_no, j.source_type, j.document_date::text, j.posting_date::text, l.account_code, p.code, w.code, m.description, l.debit, l.credit
		FROM finance.journal_vouchers j JOIN finance.jv_lines l ON l.jv_id = j.id JOIN finance.coa_mappings m ON m.event = l.event AND m.leg = l.leg
		LEFT JOIN project.projects p ON p.id = j.project_id LEFT JOIN project.wbs_codes w ON w.id = l.wbs_id WHERE j.batch_id = $1 ORDER BY j.doc_no, l.event, w.code, l.leg DESC`, batch)
	if err != nil {
		return nil, err
	}
	var out []voucher
	var v voucher
	var l line
	_, err = pgx.ForEachRow(rows, []any{&v.Key, &v.DocNo, &v.SourceType, &v.DocumentDate, &v.PostingDate, &l.Account, &l.Project, &l.WBS, &l.Text, &l.Debit, &l.Credit}, func() error {
		if len(out) == 0 || out[len(out)-1].Key != v.Key {
			out = append(out, v)
		}
		last := &out[len(out)-1]
		last.Lines = append(last.Lines, l)
		return nil
	})
	return out, err
}

// Send ส่งหนึ่งชุดเข้า ERP คิวงานเรียกซ้ำเมื่อคืน error จนครบ maxTries
// ERP กันรายการซ้ำด้วย jvUniqueId ชุดที่ ERP รับแล้วแต่คำตอบหายจึงส่งใหม่ได้
func (s *Service) Send(ctx context.Context, id uuid.UUID) error {
	var failure error
	err := s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		b, err := lockBatch(ctx, tx, id)
		if err != nil || b.Status != "READY" {
			return err
		}
		if b.Vouchers, err = vouchers(ctx, tx, id); err != nil {
			return err
		}
		var out erpResponse
		if failure = s.erp.Call(ctx, http.MethodPost, b.BatchNo, b.erpRequest, &out); failure == nil {
			failure = b.missing(out)
		}
		if failure != nil {
			return b.fail(ctx, tx, failure)
		}
		for _, v := range out.Vouchers {
			if _, err := tx.Exec(ctx, `UPDATE finance.journal_vouchers SET erp_reference = nullif($3, '') WHERE batch_id = $1 AND jv_unique_id = $2`, id, v.Key, v.Reference); err != nil {
				return err
			}
		}
		return b.post(ctx, tx, out.TotalDebit, out.TotalCredit, nil)
	})
	if rejected := new(remote.Rejected); errors.As(failure, &rejected) {
		failure = nil // ข้อมูลเดิมส่งซ้ำก็ถูกปฏิเสธ รอให้คนแก้แล้วกดส่งใหม่
	}
	return errors.Join(err, failure)
}

func (b lockedBatch) missing(out erpResponse) error {
	for _, v := range b.Vouchers {
		if !slices.ContainsFunc(out.Vouchers, func(x struct {
			Key       string `json:"jvUniqueId"`
			Reference string `json:"reference"`
		}) bool {
			return x.Key == v.Key
		}) {
			return fmt.Errorf("ERP did not confirm %s", v.Key)
		}
	}
	return nil
}

func (b lockedBatch) fail(ctx context.Context, tx pgx.Tx, cause error) error {
	b.Tries++
	rejected := new(remote.Rejected)
	status, title := "READY", fmt.Sprintf("ส่งใบสำคัญบัญชี %s เข้า ERP ไม่สำเร็จ (ครั้งที่ %d จาก %d)", b.BatchNo, b.Tries, maxTries)
	if errors.As(cause, &rejected) || b.Tries >= maxTries {
		status, title = "FAILED", "หยุดส่งใบสำคัญบัญชี "+b.BatchNo+" เข้า ERP แล้ว โปรดตรวจสอบและกดส่งใหม่"
	}
	if _, err := tx.Exec(ctx, `UPDATE integration.gl_batches SET status = $2, tries = $3, error = $4 WHERE id = $1`, b.ID, status, b.Tries, cause.Error()); err != nil {
		return err
	}
	if status == "FAILED" {
		if _, err := tx.Exec(ctx, `UPDATE finance.journal_vouchers SET status = 'FAILED' WHERE batch_id = $1`, b.ID); err != nil {
			return err
		}
	}
	if err := notify.Role(ctx, tx, "SYSTEM_ADMIN", "ERP_FAILED", title, "/integrations"); err != nil {
		return err
	}
	if err := notify.Role(ctx, tx, "ACCOUNTING_MANAGER", "ERP_FAILED", title, "/gl/"+b.ID.String()); err != nil {
		return err
	}
	return audit.Write(ctx, tx, audit.SystemUser, "SEND_FAILED", docBatch, b.ID.String(), map[string]any{"doc_no": b.BatchNo, "try": b.Tries, "error": cause.Error()})
}

func (b lockedBatch) post(ctx context.Context, tx pgx.Tx, debit, credit decimal.Decimal, by *uuid.UUID) error {
	if _, err := tx.Exec(ctx, `UPDATE integration.gl_batches SET status = 'POSTED', erp_debit = $2, erp_credit = $3, posted_at = now(), confirmed_by = $4, error = NULL WHERE id = $1`, b.ID, debit, credit, by); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE finance.journal_vouchers SET status = 'POSTED' WHERE batch_id = $1`, b.ID); err != nil {
		return err
	}
	if !debit.Equal(b.TotalDebit) || !credit.Equal(b.TotalCredit) {
		if err := notify.Role(ctx, tx, "ACCOUNTING_MANAGER", "CONTROL_TOTAL_DIFF", "ยอดรวมใน ERP ไม่ตรงกับ ECMS ของชุด "+b.BatchNo, "/gl/"+b.ID.String()); err != nil {
			return err
		}
	}
	actor := audit.SystemUser
	if by != nil {
		actor = *by
	}
	return audit.Write(ctx, tx, actor, "POST", docBatch, b.ID.String(), map[string]any{"doc_no": b.BatchNo, "erp_debit": debit, "erp_credit": credit})
}

// ---- API

type BatchSummary struct {
	ID          uuid.UUID        `json:"id"`
	DocNo       string           `json:"docNo"`
	BatchDate   string           `json:"batchDate"`
	TriggeredBy string           `json:"triggeredBy"`
	Vouchers    int              `json:"vouchers"`
	Debit       decimal.Decimal  `json:"debit"`
	Credit      decimal.Decimal  `json:"credit"`
	ERPDebit    *decimal.Decimal `json:"erpDebit"`
	ERPCredit   *decimal.Decimal `json:"erpCredit"`
	Status      string           `json:"status"`
	Tries       int              `json:"tries"`
	Error       *string          `json:"error"`
	ConfirmedBy *string          `json:"confirmedBy"`
	CreatedAt   time.Time        `json:"createdAt"`
	PostedAt    *time.Time       `json:"postedAt"`
}

const batchSQL = `
	SELECT b.id, b.doc_no, b.batch_date::text, u.display_name, (SELECT count(*) FROM finance.journal_vouchers j WHERE j.batch_id = b.id), b.total_debit, b.total_credit, b.erp_debit, b.erp_credit,
	  b.status, b.tries, b.error, c.display_name, b.created_at, b.posted_at
	FROM integration.gl_batches b JOIN iam.users u ON u.id = b.triggered_by LEFT JOIN iam.users c ON c.id = b.confirmed_by`

// Overview คือรายงานกระทบยอดรายวันและงานที่ค้าง
type Overview struct {
	Connected bool           `json:"connected"`
	Waiting   int            `json:"waiting"`  // JV ที่สร้างแล้วแต่ยังไม่จัดชุด
	Unmapped  int            `json:"unmapped"` // เหตุการณ์ที่ยังไม่มีรหัสบัญชี
	Batches   []BatchSummary `json:"batches"`
}

func (s *Service) ListBatches(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	out := Overview{Connected: s.erp.Configured()}
	err := s.db.InTx(ctx, auth.Current(ctx).Scope, func(tx pgx.Tx) (err error) {
		if err = tx.QueryRow(ctx, `
			SELECT (SELECT count(*) FROM finance.journal_vouchers WHERE batch_id IS NULL), (SELECT count(DISTINCT event) FROM finance.coa_mappings WHERE account_code IS NULL)`).Scan(&out.Waiting, &out.Unmapped); err != nil {
			return err
		}
		out.Batches, err = db.List[BatchSummary](ctx, tx, batchSQL+` ORDER BY b.created_at DESC LIMIT 200`)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

type Batch struct {
	BatchSummary
	Lines     []BatchVoucher `json:"items"`
	Connected bool           `json:"connected"`
	Actions   []string       `json:"actions"`
}

type BatchVoucher struct {
	ID           uuid.UUID       `json:"id"`
	DocNo        string          `json:"docNo"`
	SourceType   string          `json:"sourceType"`
	SourceID     uuid.UUID       `json:"sourceId"`
	ProjectCode  *string         `json:"projectCode"`
	DocumentDate string          `json:"documentDate"`
	PostingDate  string          `json:"postingDate"`
	Amount       decimal.Decimal `json:"amount"`
	Reference    *string         `json:"reference"`
	Status       string          `json:"status"`
}

func (s *Service) respondBatch(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	d := Batch{Connected: s.erp.Configured(), Actions: []string{}}
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		found, err := db.List[BatchSummary](ctx, tx, batchSQL+` WHERE b.id = $1`, id)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return httpx.ErrNotFound
		}
		d.BatchSummary = found[0]
		d.Lines, err = db.List[BatchVoucher](ctx, tx, `
			SELECT j.id, j.doc_no, j.source_type, j.source_id, p.code, j.document_date::text, j.posting_date::text, (SELECT sum(debit) FROM finance.jv_lines WHERE jv_id = j.id), j.erp_reference, j.status
			FROM finance.journal_vouchers j LEFT JOIN project.projects p ON p.id = j.project_id WHERE j.batch_id = $1 ORDER BY j.doc_no LIMIT 2000`, id)
		return err
	})
	if err != nil {
		return err
	}
	if d.Status != "POSTED" {
		if s.erp.Configured() && u.Can("gl", "CREATE") && (d.Status == "FAILED" || d.Tries == 0) {
			d.Actions = append(d.Actions, "SEND")
		}
		if u.Can("gl", "UPDATE") {
			d.Actions = append(d.Actions, "CONFIRM")
		}
	}
	return httpx.JSON(w, status, d)
}

func (s *Service) GetBatch(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondBatch(w, r, http.StatusOK, id)
}

// CreateBatch จัดชุดทันทีโดยไม่รอรอบ 23:00 น.
func (s *Service) CreateBatch(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var id uuid.UUID
	err := s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, struct{ Kind string }{docBatch}, func() (uuid.UUID, error) { return s.createBatch(ctx, tx, u.ID) })
		return err
	})
	if err != nil {
		return err
	}
	if id == uuid.Nil {
		return httpx.NewError(http.StatusUnprocessableEntity, "NOTHING_TO_SEND", "ไม่มีใบสำคัญบัญชีที่พร้อมส่ง ถ้ามีเหตุการณ์ที่ยังไม่กำหนดรหัสบัญชี โปรดกำหนดก่อน")
	}
	return s.respondBatch(w, r, http.StatusCreated, id)
}

// ResendBatch นำชุดที่หยุดส่งแล้วกลับเข้าคิว
func (s *Service) ResendBatch(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	if !s.erp.Configured() {
		return httpx.NewError(http.StatusUnprocessableEntity, "NOT_CONNECTED", "ยังไม่ได้เชื่อมต่อ ERP โปรดนำเข้าด้วยไฟล์แล้วยืนยันยอด")
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		b, err := lockBatch(ctx, tx, id)
		if err != nil {
			return err
		}
		if b.Status == "POSTED" {
			return httpx.ErrConflict
		}
		if b.Status == "READY" { // ชุดที่จัดไว้ก่อนเชื่อมต่อยังไม่มีงานในคิว
			var queued bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM core.jobs WHERE kind = $1 AND status = 'READY' AND payload ->> 'batch' = $2)`, JobSend, id.String()).Scan(&queued); err != nil {
				return err
			}
			if queued {
				return httpx.NewError(http.StatusConflict, "ALREADY_QUEUED", "ชุดนี้อยู่ในคิวส่งแล้ว ระบบจะลองใหม่ให้เอง")
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE integration.gl_batches SET status = 'READY', tries = 0 WHERE id = $1`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE finance.journal_vouchers SET status = 'READY' WHERE batch_id = $1`, id); err != nil {
			return err
		}
		if b.Status == "FAILED" { // ERP อาจปฏิเสธเพราะรหัสบัญชีผิด จึงใช้รหัสล่าสุดในผังบัญชี
			if _, err := tx.Exec(ctx, `
				UPDATE finance.jv_lines l SET account_code = m.account_code FROM finance.coa_mappings m, finance.journal_vouchers j
				WHERE m.event = l.event AND m.leg = l.leg AND m.account_code IS NOT NULL AND j.id = l.jv_id AND j.batch_id = $1`, id); err != nil {
				return err
			}
		}
		if err := jobs.Enqueue(ctx, tx, JobSend, "", batchJob{id}); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "RESEND", docBatch, id.String(), map[string]any{"doc_no": b.BatchNo})
	})
	if err != nil {
		return err
	}
	return s.respondBatch(w, r, http.StatusOK, id)
}

// ConfirmBatch ใช้เมื่อนำเข้า ERP ด้วยไฟล์ ผู้จัดการบัญชีกรอกยอดที่ ERP แสดง ยอดต้องตรงจึงจะปิดชุดได้
func (s *Service) ConfirmBatch(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Debit  decimal.Decimal `json:"debit"`
		Credit decimal.Decimal `json:"credit"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		b, err := lockBatch(ctx, tx, id)
		if err != nil {
			return err
		}
		if b.Status == "POSTED" {
			return httpx.ErrConflict
		}
		f := valid.Fields{}
		f.Check(in.Debit.Equal(b.TotalDebit), "debit", "ต้องตรงกับยอดใน ECMS "+b.TotalDebit.StringFixed(2)+" บาท")
		f.Check(in.Credit.Equal(b.TotalCredit), "credit", "ต้องตรงกับยอดใน ECMS "+b.TotalCredit.StringFixed(2)+" บาท")
		if err := f.Err(); err != nil {
			return err
		}
		return b.post(ctx, tx, in.Debit, in.Credit, &u.ID)
	})
	if err != nil {
		return err
	}
	return s.respondBatch(w, r, http.StatusOK, id)
}

// DownloadBatch คืนทุกบรรทัดของชุดเป็น Excel สำหรับนำเข้า ERP เอง
func (s *Service) DownloadBatch(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
	var list []voucher
	var b lockedBatch
	if err := s.db.InTx(ctx, auth.Current(ctx).Scope, func(tx pgx.Tx) (err error) {
		if b, err = lockBatch(ctx, tx, id); err != nil {
			return err
		}
		list, err = vouchers(ctx, tx, id)
		return err
	}); err != nil {
		return err
	}
	f := excelize.NewFile()
	defer f.Close()
	name := f.GetSheetName(0)
	rows := [][]any{{"jv_unique_id", "เลขที่ JV", "วันที่เอกสาร", "วันที่ลงบัญชี", "ประเภท", "รหัสบัญชี", "โครงการ", "WBS", "คำอธิบาย", "เดบิต", "เครดิต"}}
	text := func(s *string) string {
		if s == nil {
			return ""
		}
		return *s
	}
	for _, v := range list {
		for _, l := range v.Lines {
			rows = append(rows, []any{v.Key, v.DocNo, v.DocumentDate, v.PostingDate, v.SourceType, l.Account, text(l.Project), text(l.WBS), l.Text, l.Debit.InexactFloat64(), l.Credit.InexactFloat64()})
		}
	}
	for i, row := range rows {
		if err := f.SetSheetRow(name, fmt.Sprintf("A%d", i+1), &row); err != nil {
			return err
		}
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="`+b.BatchNo+`.xlsx"`)
	if err := f.Write(w); err != nil {
		slog.WarnContext(ctx, "write batch file", "error", err)
	}
	return nil
}

type VoucherLine struct {
	Account     *string         `json:"accountCode"`
	Description string          `json:"description"`
	WBSCode     *string         `json:"wbsCode"`
	Debit       decimal.Decimal `json:"debit"`
	Credit      decimal.Decimal `json:"credit"`
}

func (s *Service) GetVoucher(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	ctx := r.Context()
	var out []VoucherLine
	if err := s.db.InTx(ctx, auth.Current(ctx).Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[VoucherLine](ctx, tx, `
			SELECT l.account_code, m.description, w.code, l.debit, l.credit FROM finance.jv_lines l JOIN finance.journal_vouchers j ON j.id = l.jv_id JOIN finance.coa_mappings m ON m.event = l.event AND m.leg = l.leg
			LEFT JOIN project.wbs_codes w ON w.id = l.wbs_id WHERE j.id = $1 ORDER BY l.event, w.code, l.leg DESC`, id)
		return err
	}); err != nil {
		return err
	}
	if len(out) == 0 {
		return httpx.ErrNotFound
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// ---- ผังบัญชี

type Mapping struct {
	Event      string  `json:"event"`
	DebitText  string  `json:"debitText"`
	Debit      *string `json:"debit"`
	CreditText string  `json:"creditText"`
	Credit     *string `json:"credit"`
}

func (s *Service) ListMappings(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	var out []Mapping
	if err := s.db.InTx(ctx, auth.Current(ctx).Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[Mapping](ctx, tx, `
			SELECT d.event, d.description, d.account_code, c.description, c.account_code FROM finance.coa_mappings d JOIN finance.coa_mappings c ON c.event = d.event AND c.leg = 'CREDIT' WHERE d.leg = 'DEBIT' ORDER BY d.event`)
		return err
	}); err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// SaveMappings แก้รหัสบัญชีหลายเหตุการณ์พร้อมกัน มีผลกับ JV ที่ยังไม่จัดชุด
func (s *Service) SaveMappings(w http.ResponseWriter, r *http.Request) error {
	var in []struct {
		Event  string `json:"event"`
		Debit  string `json:"debit"`
		Credit string `json:"credit"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	f := valid.Fields{}
	f.Check(len(in) > 0 && len(in) <= 200, "events", "ไม่มีรายการที่แก้")
	for i := range in {
		in[i].Debit, in[i].Credit = strings.TrimSpace(in[i].Debit), strings.TrimSpace(in[i].Credit)
		f.Check(len(in[i].Debit) <= 40, in[i].Event+".debit", "ยาวเกิน 40 ตัวอักษร")
		f.Check(len(in[i].Credit) <= 40, in[i].Event+".credit", "ยาวเกิน 40 ตัวอักษร")
	}
	if err := f.Err(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		for _, m := range in {
			tag, err := tx.Exec(ctx, `UPDATE finance.coa_mappings SET account_code = nullif(CASE leg WHEN 'DEBIT' THEN $2 ELSE $3 END, '') WHERE event = $1`, m.Event, m.Debit, m.Credit)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return httpx.ErrNotFound
			}
			if err := audit.Write(ctx, tx, u.ID, "UPDATE", docMapping, m.Event, map[string]any{"debit": m.Debit, "credit": m.Credit}); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	return s.ListMappings(w, r)
}
