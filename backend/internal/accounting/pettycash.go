package accounting

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/cost"
	"ecms/backend/internal/finance"
	"ecms/backend/internal/platform/attach"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/notify"
	"ecms/backend/internal/platform/valid"
)

const (
	kindExpense       = "EXPENSE"
	kindReplenishment = "REPLENISHMENT"
	maxReceipts       = 10
)

var expenseCategories = []string{"FUEL", "MATERIAL", "TRANSPORT", "TOOLS", "MEALS", "UTILITIES", "REPAIR", "OTHER"}

// ---- กองทุนเงินสดย่อย

type CashCount struct {
	ID        uuid.UUID       `json:"id"`
	CountedOn string          `json:"countedOn"`
	CountedBy string          `json:"countedBy"`
	Expected  decimal.Decimal `json:"expected"`
	Counted   decimal.Decimal `json:"counted"`
	Note      *string         `json:"note"`
	fund      uuid.UUID
}

// Fund คือวงเงินทดรองจ่ายของโครงการ Balance คือยอดหลังใบที่อนุมัติแล้ว ส่วน Cash คือเงินสดที่ควรมีในมือ
type Fund struct {
	ID            uuid.UUID       `json:"id"`
	ProjectID     uuid.UUID       `json:"projectId"`
	ProjectCode   string          `json:"projectCode"`
	ProjectName   string          `json:"projectName"`
	CustodianID   uuid.UUID       `json:"custodianId"`
	Custodian     string          `json:"custodian"`
	Limit         decimal.Decimal `json:"limit"`
	Balance       decimal.Decimal `json:"balance"`
	Pending       decimal.Decimal `json:"pending"`
	Cash          decimal.Decimal `json:"cash"`
	CountedMonth  bool            `json:"countedThisMonth"`
	LastCountedOn *string         `json:"lastCountedOn"`
	Version       int             `json:"version"`
	IsCustodian   bool            `json:"isCustodian"`
	Counts        []CashCount     `json:"counts"`
}

const fundSQL = `
	SELECT f.id, p.id, p.code, p.name, f.custodian_id, u.display_name, f.imprest_limit, f.balance, x.pending, f.balance - x.pending,
	  coalesce(c.last >= date_trunc('month', $1::date), false), c.last::text, f.version, f.custodian_id = $2
	FROM finance.petty_cash_funds f JOIN project.projects p ON p.id = f.project_id JOIN iam.users u ON u.id = f.custodian_id
	CROSS JOIN LATERAL (SELECT coalesce(sum(amount), 0) AS pending FROM finance.petty_cash_vouchers v WHERE v.fund_id = f.id AND v.kind = 'EXPENSE' AND v.status = 'PENDING_APPROVAL') x
	CROSS JOIN LATERAL (SELECT max(counted_on) AS last FROM finance.cash_counts n WHERE n.fund_id = f.id) c`

func (s *Service) ListFunds(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	out := []Fund{}
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, fundSQL+` ORDER BY p.code`, db.Today(), u.ID)
		if err != nil {
			return err
		}
		index := map[uuid.UUID]int{}
		if out, err = pgx.AppendRows(out, rows, func(row pgx.CollectableRow) (f Fund, err error) {
			err = row.Scan(&f.ID, &f.ProjectID, &f.ProjectCode, &f.ProjectName, &f.CustodianID, &f.Custodian, &f.Limit, &f.Balance, &f.Pending, &f.Cash, &f.CountedMonth, &f.LastCountedOn, &f.Version, &f.IsCustodian)
			f.Counts = []CashCount{}
			return f, err
		}); err != nil {
			return err
		}
		for i, f := range out {
			index[f.ID] = i
		}
		rows, err = tx.Query(ctx, `
			SELECT c.fund_id, c.id, c.counted_on::text, u.display_name, c.system_balance, c.counted_amount, c.note FROM finance.cash_counts c JOIN iam.users u ON u.id = c.counted_by
			ORDER BY c.created_at DESC LIMIT 500`)
		if err != nil {
			return err
		}
		var c CashCount
		_, err = pgx.ForEachRow(rows, []any{&c.fund, &c.ID, &c.CountedOn, &c.CountedBy, &c.Expected, &c.Counted, &c.Note}, func() error {
			if i, ok := index[c.fund]; ok {
				out[i].Counts = append(out[i].Counts, c)
			}
			return nil
		})
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

type Custodian struct {
	ProjectID   uuid.UUID `json:"projectId"`
	ProjectCode string    `json:"projectCode"`
	ProjectName string    `json:"projectName"`
	UserID      uuid.UUID `json:"userId"`
	Name        string    `json:"name"`
}

// ListCustodians คืนธุรการหน้างานของแต่ละโครงการ ซึ่งเป็นผู้ถือเงินสดย่อยได้ (FR-5.7)
func (s *Service) ListCustodians(w http.ResponseWriter, r *http.Request) error {
	return list[Custodian](s, w, r, `
		SELECT p.id, p.code, p.name, u.id, u.display_name FROM project.project_members m JOIN project.projects p ON p.id = m.project_id JOIN iam.users u ON u.id = m.user_id
		WHERE m.role_code = 'SITE_ADMIN' AND m.removed_at IS NULL AND u.status = 'ACTIVE' AND p.status IN ('ACTIVE','ON_HOLD') ORDER BY p.code, u.display_name`)
}

// SaveFund ตั้งวงเงินครั้งแรก หรือเปลี่ยนวงเงินและผู้ถือเงิน ทำได้เฉพาะผู้จัดการบัญชี
func (s *Service) SaveFund(w http.ResponseWriter, r *http.Request) error {
	project, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		CustodianID uuid.UUID       `json:"custodianId"`
		Limit       decimal.Decimal `json:"limit"`
		Version     int             `json:"version"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	f := valid.Fields{}
	f.Check(in.Limit.Sign() > 0 && valid.Decimal(in.Limit, 2), "limit", messageMoney)
	if err := f.Err(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if !u.HasRole("ACCOUNTING_MANAGER") {
		return httpx.ErrForbidden
	}
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		var ok bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM project.project_members m JOIN iam.users u ON u.id = m.user_id WHERE m.project_id = $1 AND m.user_id = $2 AND m.role_code = 'SITE_ADMIN' AND m.removed_at IS NULL AND u.status = 'ACTIVE')`,
			project, in.CustodianID).Scan(&ok); err != nil {
			return err
		}
		if !ok {
			return httpx.Invalid(map[string]string{"custodianId": "ผู้ถือเงินต้องเป็นธุรการหน้างานในทีมของโครงการนี้"})
		}
		var old struct {
			ID, Custodian  uuid.UUID
			Limit, Balance decimal.Decimal
			Pending        decimal.Decimal
			Version        int
		}
		err := tx.QueryRow(ctx, `SELECT id, custodian_id, imprest_limit, balance, version FROM finance.petty_cash_funds WHERE project_id = $1 FOR UPDATE`, project).
			Scan(&old.ID, &old.Custodian, &old.Limit, &old.Balance, &old.Version)
		if errors.Is(err, pgx.ErrNoRows) {
			if in.Version != 0 {
				return httpx.ErrConflict
			}
			err = tx.QueryRow(ctx, `INSERT INTO finance.petty_cash_funds (project_id, custodian_id, imprest_limit, balance) VALUES ($1, $2, $3, $3) RETURNING id`, project, in.CustodianID, in.Limit).Scan(&old.ID)
			if db.Violates(err, "petty_cash_funds_project_id_key") {
				return httpx.ErrConflict
			}
			if err != nil {
				return err
			}
			return audit.Write(ctx, tx, u.ID, "CREATE", docFund, old.ID.String(), map[string]any{"project": project, "limit": in.Limit, "custodian": in.CustodianID})
		}
		if err != nil {
			return err
		}
		if old.Version != in.Version {
			return httpx.ErrConflict
		}
		var open int
		if err := tx.QueryRow(ctx, `
			SELECT coalesce(sum(amount) FILTER (WHERE kind = 'EXPENSE' AND status = 'PENDING_APPROVAL'), 0), count(*) FILTER (WHERE status IN ('DRAFT','RETURNED','PENDING_APPROVAL'))
			FROM finance.petty_cash_vouchers WHERE fund_id = $1`, old.ID).Scan(&old.Pending, &open); err != nil {
			return err
		}
		if in.CustodianID != old.Custodian && open > 0 {
			return httpx.Invalid(map[string]string{"custodianId": "ยังมีใบเงินสดย่อยที่ค้างอยู่ โปรดปิดให้ครบก่อนเปลี่ยนผู้ถือเงิน"})
		}
		// เพิ่มหรือลดวงเงินคือการเติมหรือเรียกเงินสดคืนตามส่วนต่าง
		balance := old.Balance.Add(in.Limit).Sub(old.Limit)
		if balance.LessThan(old.Pending) {
			return httpx.Invalid(map[string]string{"limit": "ลดวงเงินต่ำกว่าเงินที่จ่ายไปแล้วไม่ได้ โปรดเบิกชดเชยก่อน"})
		}
		if _, err := tx.Exec(ctx, `UPDATE finance.petty_cash_funds SET custodian_id = $2, imprest_limit = $3, balance = $4, version = version + 1 WHERE id = $1`, old.ID, in.CustodianID, in.Limit, balance); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docFund, old.ID.String(), map[string]any{"old_limit": old.Limit, "limit": in.Limit, "old_custodian": old.Custodian, "custodian": in.CustodianID})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// CountFund บันทึกผลสุ่มตรวจนับเงินสด ผู้นับต้องเป็นฝ่ายบัญชีและไม่ใช่ผู้ถือเงิน
func (s *Service) CountFund(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Counted decimal.Decimal `json:"counted"`
		Note    string          `json:"note"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	f := valid.Fields{}
	f.Check(valid.Decimal(in.Counted, 2), "counted", "ต้องไม่ติดลบและมีทศนิยมไม่เกิน 2 ตำแหน่ง")
	checkNote(f, &in.Note, "note")
	if err := f.Err(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if !u.HasRole("ACCOUNTING_MANAGER", "SENIOR_ACCOUNTANT") {
		return httpx.ErrForbidden
	}
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT 1 FROM finance.petty_cash_funds WHERE id = $1 FOR UPDATE`, id); err != nil {
			return err
		}
		var project, custodian uuid.UUID
		var expected decimal.Decimal
		err := tx.QueryRow(ctx, `SELECT q.project_id, q.custodian_id, q.cash FROM (SELECT f.id, f.project_id, f.custodian_id, f.balance -
			coalesce((SELECT sum(amount) FROM finance.petty_cash_vouchers v WHERE v.fund_id = f.id AND v.kind = 'EXPENSE' AND v.status = 'PENDING_APPROVAL'), 0) AS cash FROM finance.petty_cash_funds f) q WHERE q.id = $1`, id).
			Scan(&project, &custodian, &expected)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		}
		if err != nil {
			return err
		}
		if custodian == u.ID {
			return httpx.ErrForbidden
		}
		if !in.Counted.Equal(expected) && in.Note == "" {
			return httpx.Invalid(map[string]string{"note": "เงินสดไม่ตรงกับยอดที่ควรมี " + expected.StringFixed(2) + " บาท โปรดระบุสาเหตุ"})
		}
		if _, err := tx.Exec(ctx, `INSERT INTO finance.cash_counts (fund_id, project_id, counted_on, counted_by, system_balance, counted_amount, note) VALUES ($1, $2, $3, $4, $5, $6, nullif($7, ''))`,
			id, project, db.Today(), u.ID, expected, in.Counted, in.Note); err != nil {
			return err
		}
		if !in.Counted.Equal(expected) {
			if err := notify.Role(ctx, tx, "ACCOUNTING_MANAGER", "CASH_COUNT_DIFF", "ตรวจนับเงินสดย่อยไม่ตรง ต่าง "+in.Counted.Sub(expected).StringFixed(2)+" บาท", "/petty-cash/funds"); err != nil {
				return err
			}
			if err := notify.ProjectPM(ctx, tx, project, "CASH_COUNT_DIFF", "ตรวจนับเงินสดย่อยไม่ตรง ต่าง "+in.Counted.Sub(expected).StringFixed(2)+" บาท", "/petty-cash/funds"); err != nil {
				return err
			}
		}
		return audit.Write(ctx, tx, u.ID, "COUNT", docFund, id.String(), map[string]any{"expected": expected, "counted": in.Counted, "note": in.Note})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// ---- ใบเงินสดย่อย

type VoucherSummary struct {
	ID           uuid.UUID       `json:"id"`
	DocNo        string          `json:"docNo"`
	Kind         string          `json:"kind"`
	ProjectID    uuid.UUID       `json:"projectId"`
	ProjectCode  string          `json:"projectCode"`
	ProjectName  string          `json:"projectName"`
	WBSID        *uuid.UUID      `json:"wbsId"`
	WBSCode      *string         `json:"wbsCode"`
	WBSName      *string         `json:"wbsName"`
	Payee        string          `json:"payee"`
	Category     string          `json:"category"`
	Amount       decimal.Decimal `json:"amount"`
	SplitFlagged bool            `json:"splitFlagged"`
	DocumentDate string          `json:"documentDate"`
	PostingDate  *string         `json:"postingDate"`
	Status       string          `json:"status"`
	CreatedBy    string          `json:"createdBy"`
	CreatedAt    time.Time       `json:"createdAt"`
	CreatorID    uuid.UUID       `json:"-"`
	Note         string          `json:"note"`
	Version      int             `json:"version"`
}

const voucherSQL = `
	SELECT v.id, v.doc_no, v.kind, p.id, p.code, p.name, w.id, w.code, w.name_th, v.payee, v.category, v.amount, v.split_flagged, v.document_date::text, v.posting_date::text, v.status,
	  u.display_name, v.created_at, v.created_by, v.note, v.version
	FROM finance.petty_cash_vouchers v JOIN project.projects p ON p.id = v.project_id JOIN iam.users u ON u.id = v.created_by LEFT JOIN project.wbs_codes w ON w.id = v.wbs_id`

func (s *Service) ListVouchers(w http.ResponseWriter, r *http.Request) error {
	return list[VoucherSummary](s, w, r, voucherSQL+` ORDER BY v.created_at DESC, v.id LIMIT 1000`)
}

type VoucherPhoto struct {
	ID         uuid.UUID `json:"id"`
	UploadedAt time.Time `json:"uploadedAt"`
}

type Voucher struct {
	VoucherSummary
	Photos  []VoucherPhoto      `json:"photos"`
	CanEdit bool                `json:"canEdit"`
	Route   *approval.RouteView `json:"route"`
}

func (s *Service) respondVoucher(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var d Voucher
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		found, err := db.List[VoucherSummary](ctx, tx, voucherSQL+` WHERE v.id = $1`, id)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return httpx.ErrNotFound
		}
		d.VoucherSummary = found[0]
		if d.Photos, err = db.List[VoucherPhoto](ctx, tx, `SELECT id, server_synced_at FROM core.attachments WHERE entity_type = $1 AND entity_id = $2 ORDER BY server_synced_at, id`, docPettyCash, id); err != nil {
			return err
		}
		d.CanEdit = d.CreatorID == u.ID && draftStatus(d.Status)
		d.Route, err = approval.LatestRoute(ctx, tx, docPettyCash, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, status, d)
}

func (s *Service) GetVoucher(w http.ResponseWriter, r *http.Request) error {
	return get(s.respondVoucher)(w, r)
}

type VoucherInput struct {
	Kind         string          `json:"kind"`
	ProjectID    uuid.UUID       `json:"projectId"`
	WBSID        *uuid.UUID      `json:"wbsId"`
	Payee        string          `json:"payee"`
	Category     string          `json:"category"`
	Amount       decimal.Decimal `json:"amount"`
	DocumentDate string          `json:"documentDate"`
	Note         string          `json:"note"`
	Version      int             `json:"version"`
}

func readVoucher(w http.ResponseWriter, r *http.Request) (in VoucherInput, err error) {
	if err = httpx.Decode(w, r, &in); err != nil {
		return in, err
	}
	f := valid.Fields{}
	f.Check(in.Kind == kindExpense || in.Kind == kindReplenishment, "kind", "โปรดเลือกประเภท")
	if in.Kind == kindReplenishment {
		in.WBSID, in.Payee, in.Category = nil, "เบิกชดเชย", kindReplenishment
	} else {
		f.Check(in.WBSID != nil, "wbsId", "โปรดเลือก WBS")
		f.Text(&in.Payee, "payee", "โปรดระบุร้านค้าหรือผู้รับเงิน")
		f.Check(slices.Contains(expenseCategories, in.Category), "category", "โปรดเลือกประเภทค่าใช้จ่าย")
	}
	f.Check(in.Amount.Sign() > 0 && valid.Decimal(in.Amount, 2), "amount", messageMoney)
	f.Check(valid.Date(in.DocumentDate) && in.DocumentDate <= db.Today(), "documentDate", messageNotFuture)
	checkNote(f, &in.Note, "note")
	return in, f.Err()
}

type lockedFund struct {
	ID, Custodian           uuid.UUID
	Limit, Balance, Pending decimal.Decimal
}

// lockFund ล็อกกองทุนก่อนใบเบิกเสมอ เพื่อให้ยอดที่รออนุมัติรวมกันไม่เกินเงินสดที่มี
func lockFund(ctx context.Context, tx pgx.Tx, project uuid.UUID) (f lockedFund, err error) {
	err = tx.QueryRow(ctx, `SELECT id, custodian_id, imprest_limit, balance FROM finance.petty_cash_funds WHERE project_id = $1 FOR UPDATE`, project).Scan(&f.ID, &f.Custodian, &f.Limit, &f.Balance)
	if errors.Is(err, pgx.ErrNoRows) {
		return f, httpx.Invalid(map[string]string{"projectId": "โครงการนี้ยังไม่ได้ตั้งวงเงินสดย่อย"})
	}
	if err != nil {
		return f, err
	}
	err = tx.QueryRow(ctx, `SELECT coalesce(sum(amount), 0) FROM finance.petty_cash_vouchers WHERE fund_id = $1 AND kind = 'EXPENSE' AND status = 'PENDING_APPROVAL'`, f.ID).Scan(&f.Pending)
	return f, err
}

func checkVoucherWBS(ctx context.Context, tx pgx.Tx, in VoucherInput) error {
	if in.WBSID == nil {
		return nil
	}
	var ok bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cost.project_budgets WHERE project_id = $1 AND wbs_id = $2)`, in.ProjectID, in.WBSID).Scan(&ok); err != nil {
		return err
	}
	if !ok {
		return httpx.Invalid(map[string]string{"wbsId": "WBS นี้ยังไม่มี Control Budget ในโครงการ"})
	}
	return nil
}

func voucherConflict(err error) error {
	if db.Violates(err, "petty_cash_one_replenishment") {
		return httpx.Invalid(map[string]string{"kind": "มีใบเบิกชดเชยที่ยังไม่เสร็จอยู่แล้ว"})
	}
	return err
}

func (s *Service) CreateVoucher(w http.ResponseWriter, r *http.Request) error {
	in, err := readVoucher(w, r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	return s.create(w, r, in, s.respondVoucher, func(tx pgx.Tx, u *auth.User) (id uuid.UUID, err error) {
		f, err := lockFund(ctx, tx, in.ProjectID)
		if err != nil {
			return id, err
		}
		if f.Custodian != u.ID {
			return id, httpx.ErrForbidden
		}
		if err := checkVoucherWBS(ctx, tx, in); err != nil {
			return id, err
		}
		docNo, err := db.NextDocNo(ctx, tx, "PC")
		if err != nil {
			return id, err
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO finance.petty_cash_vouchers (doc_no, fund_id, project_id, kind, wbs_id, payee, category, amount, document_date, note, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11) RETURNING id`,
			docNo, f.ID, in.ProjectID, in.Kind, in.WBSID, in.Payee, in.Category, in.Amount, in.DocumentDate, in.Note, u.ID).Scan(&id); err != nil {
			return id, voucherConflict(err)
		}
		return id, audit.Write(ctx, tx, u.ID, "CREATE", docPettyCash, id.String(), map[string]any{"doc_no": docNo, "amount": in.Amount})
	})
}

type lockedVoucher struct {
	header
	DocNo        string
	Project      uuid.UUID
	Kind         string
	WBS          *uuid.UUID
	Payee        string
	Amount       decimal.Decimal
	DocumentDate string
	Fund         lockedFund
}

func lockVoucher(ctx context.Context, tx pgx.Tx, id uuid.UUID) (v lockedVoucher, err error) {
	err = tx.QueryRow(ctx, `SELECT project_id FROM finance.petty_cash_vouchers WHERE id = $1`, id).Scan(&v.Project)
	if errors.Is(err, pgx.ErrNoRows) {
		return v, httpx.ErrNotFound
	}
	if err != nil {
		return v, err
	}
	if v.Fund, err = lockFund(ctx, tx, v.Project); err != nil {
		return v, err
	}
	err = tx.QueryRow(ctx, `SELECT created_by, status, version, doc_no, kind, wbs_id, payee, amount, document_date::text FROM finance.petty_cash_vouchers WHERE id = $1 FOR UPDATE`, id).
		Scan(&v.Creator, &v.Status, &v.Version, &v.DocNo, &v.Kind, &v.WBS, &v.Payee, &v.Amount, &v.DocumentDate)
	return v, err
}

func (s *Service) UpdateVoucher(w http.ResponseWriter, r *http.Request) error {
	in, err := readVoucher(w, r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	return s.change(w, r, s.respondVoucher, func(tx pgx.Tx, u *auth.User, id uuid.UUID) error {
		v, err := lockVoucher(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := v.editable(u, in.Version); err != nil {
			return err
		}
		if in.ProjectID != v.Project || in.Kind != v.Kind {
			return httpx.Invalid(map[string]string{"kind": "เปลี่ยนโครงการหรือประเภทไม่ได้ โปรดยกเลิกแล้วสร้างใบใหม่"})
		}
		if err := checkVoucherWBS(ctx, tx, in); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE finance.petty_cash_vouchers SET wbs_id = $2, payee = $3, category = $4, amount = $5, document_date = $6, note = $7, version = version + 1 WHERE id = $1`,
			id, in.WBSID, in.Payee, in.Category, in.Amount, in.DocumentDate, in.Note); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docPettyCash, id.String(), map[string]any{"doc_no": v.DocNo, "amount": in.Amount})
	})
}

func (s *Service) SubmitVoucher(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	return s.command(w, r, s.respondVoucher, func(tx pgx.Tx, u *auth.User, id uuid.UUID, version int) error {
		v, err := lockVoucher(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := v.editable(u, version); err != nil {
			return err
		}
		routed, split, title := v.Amount, false, "เบิกชดเชยเงินสดย่อย"
		if v.Kind == kindReplenishment {
			if left := v.Fund.Limit.Sub(v.Fund.Balance); v.Amount.GreaterThan(left) {
				return httpx.Invalid(map[string]string{"amount": "เบิกชดเชยได้ไม่เกิน " + left.StringFixed(2) + " บาท ตามใบจ่ายที่อนุมัติแล้ว"})
			}
		} else {
			title = "เงินสดย่อย " + v.Payee
			if routed, split, err = s.checkExpense(ctx, tx, id, v); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE finance.petty_cash_vouchers SET status = 'PENDING_APPROVAL', submitted_at = now(), split_flagged = $2, version = version + 1 WHERE id = $1`, id, split); err != nil {
			return err
		}
		if split {
			if err := approval.LogSplit(ctx, tx, docPettyCash, id, v.DocNo, &v.Project, v.Amount, routed, u.ID); err != nil {
				return err
			}
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docPettyCash, DocID: id, DocNo: v.DocNo, Title: title, Variant: v.Kind,
			ProjectID: &v.Project, Amount: v.Amount, RoutedAmount: routed, CreatedBy: u.ID})
	})
}

// checkExpense ตรวจใบเสร็จ เงินสด และงบ แล้วรวมยอดใบอื่นของผู้รับเงินรายเดียวกันตามกฎ Anti-Splitting
func (s *Service) checkExpense(ctx context.Context, tx pgx.Tx, id uuid.UUID, v lockedVoucher) (routed decimal.Decimal, split bool, err error) {
	var photos int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM core.attachments WHERE entity_type = $1 AND entity_id = $2`, docPettyCash, id).Scan(&photos); err != nil {
		return routed, false, err
	}
	if photos == 0 {
		return routed, false, httpx.Invalid(map[string]string{"photos": "ต้องแนบรูปใบเสร็จอย่างน้อย 1 รูป"})
	}
	if cash := v.Fund.Balance.Sub(v.Fund.Pending); v.Amount.GreaterThan(cash) {
		return routed, false, httpx.Invalid(map[string]string{"amount": "เงินสดย่อยเหลือ " + cash.StringFixed(2) + " บาท โปรดเบิกชดเชยก่อน"})
	}
	var remaining decimal.Decimal
	if err := tx.QueryRow(ctx, `SELECT control_budget - committed - uninstalled - actual FROM cost.project_budgets WHERE project_id = $1 AND wbs_id = $2`, v.Project, v.WBS).Scan(&remaining); err != nil {
		return routed, false, err
	}
	if v.Amount.GreaterThan(remaining) {
		return routed, false, cost.ErrOverBudget
	}
	var others decimal.Decimal
	if err := tx.QueryRow(ctx, `
		SELECT coalesce(sum(amount), 0) FROM finance.petty_cash_vouchers WHERE project_id = $1 AND kind = 'EXPENSE' AND id <> $2 AND status IN ('PENDING_APPROVAL','APPROVED')
		  AND lower(regexp_replace(payee, '\s+', '', 'g')) = lower(regexp_replace($3, '\s+', '', 'g')) AND submitted_at >= `+approval.SplitWindow, v.Project, id, v.Payee).Scan(&others); err != nil {
		return routed, false, err
	}
	return approval.SplitRoute(ctx, tx, docPettyCash, v.Kind, v.Amount, others)
}

func (s *Service) CancelVoucher(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	return s.command(w, r, s.respondVoucher, func(tx pgx.Tx, u *auth.User, id uuid.UUID, version int) error {
		v, err := lockVoucher(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := v.editable(u, version); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE finance.petty_cash_vouchers SET status = 'CANCELLED', version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "CANCEL", docPettyCash, id.String(), map[string]any{"doc_no": v.DocNo})
	})
}

// onVoucherDecided เมื่ออนุมัติ ใบจ่ายลงต้นทุนจริงและลดเงินกองทุน ใบเบิกชดเชยเติมเงินกองทุน
func (s *Service) onVoucherDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, by uuid.UUID) error {
	var posting *string
	if outcome == approval.Approved {
		v, err := lockVoucher(ctx, tx, id)
		if err != nil {
			return err
		}
		date, err := finance.PostingDate(ctx, tx, v.DocumentDate)
		if err != nil {
			return err
		}
		posting = &date
		change := v.Amount
		if v.Kind == kindExpense {
			change = change.Neg()
			remaining, err := cost.Post(ctx, tx, cost.Entry{ProjectID: v.Project, WBSID: *v.WBS, Event: "PETTY_CASH", SourceType: docPettyCash, SourceID: id, Actual: v.Amount,
				DocumentDate: v.DocumentDate, PostingDate: date, By: by})
			if err != nil {
				return err
			}
			if remaining.Sign() < 0 {
				return cost.ErrOverBudget
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE finance.petty_cash_funds SET balance = balance + $2 WHERE id = $1`, v.Fund.ID, change); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `UPDATE finance.petty_cash_vouchers SET status = $2, posting_date = $3, version = version + 1 WHERE id = $1`, id, outcome, posting)
	return err
}

// ---- รูปใบเสร็จ

func photoIDs(r *http.Request) (voucher, photo uuid.UUID, err error) {
	if voucher, err = httpx.PathID(r, "id"); err == nil {
		photo, err = httpx.PathID(r, "photoId")
	}
	return voucher, photo, err
}

// draftVoucher ล็อกใบที่ผู้ใช้ยังแก้รูปได้
func draftVoucher(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID) (project uuid.UUID, err error) {
	var h header
	err = tx.QueryRow(ctx, `SELECT project_id, created_by, status, version FROM finance.petty_cash_vouchers WHERE id = $1 FOR UPDATE`, id).Scan(&project, &h.Creator, &h.Status, &h.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return project, httpx.ErrNotFound
	}
	if err != nil {
		return project, err
	}
	return project, h.editable(u, h.Version)
}

func (s *Service) PutVoucherPhoto(w http.ResponseWriter, r *http.Request) error {
	id, photoID, err := photoIDs(r)
	if err != nil {
		return err
	}
	photo, err := attach.ReadUpload(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		project, err := draftVoucher(ctx, tx, u, id)
		if err != nil {
			return err
		}
		var others int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM core.attachments WHERE entity_type = $1 AND entity_id = $2 AND id <> $3`, docPettyCash, id, photoID).Scan(&others); err != nil {
			return err
		}
		if others >= maxReceipts {
			return httpx.NewError(http.StatusUnprocessableEntity, "TOO_MANY_PHOTOS", "ใบเงินสดย่อยหนึ่งใบมีรูปได้ไม่เกิน 10 รูป")
		}
		added, err := attach.Save(ctx, tx, s.files, photoID, attach.Owner{Type: docPettyCash, ID: id, ProjectID: &project, Financial: true}, photo, u.ID)
		if err != nil || !added {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "ADD_PHOTO", docPettyCash, id.String(), map[string]any{"photo": photoID})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Service) DeleteVoucherPhoto(w http.ResponseWriter, r *http.Request) error {
	id, photoID, err := photoIDs(r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var key string
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		if _, err := draftVoucher(ctx, tx, u, id); err != nil {
			return err
		}
		err := tx.QueryRow(ctx, `DELETE FROM core.attachments WHERE id = $1 AND entity_type = $2 AND entity_id = $3 RETURNING object_key`, photoID, docPettyCash, id).Scan(&key)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		}
		if err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "REMOVE_PHOTO", docPettyCash, id.String(), map[string]any{"photo": photoID})
	})
	if err != nil {
		return err
	}
	if err := s.files.Delete(ctx, key); err != nil { // แถวถูกลบแล้ว ไฟล์ที่ค้างจึงไม่มีใครเปิดได้
		slog.WarnContext(ctx, "delete receipt", "key", key, "error", err)
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Service) GetVoucherPhoto(w http.ResponseWriter, r *http.Request) error {
	id, photoID, err := photoIDs(r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	return s.db.InTx(ctx, auth.Current(ctx).Scope, func(tx pgx.Tx) error {
		var visible bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM finance.petty_cash_vouchers WHERE id = $1)`, id).Scan(&visible); err != nil {
			return err
		}
		if !visible {
			return httpx.ErrNotFound
		}
		return attach.Serve(ctx, w, tx, s.files, photoID, docPettyCash, id)
	})
}
