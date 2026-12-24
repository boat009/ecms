package subcon

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/finance"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/valid"
)

var errWarranty = httpx.NewError(http.StatusUnprocessableEntity, "WARRANTY_NOT_DUE", "ยังไม่ครบกำหนดประกันผลงาน จึงคืนเงินประกันไม่ได้")

type ReleaseSummary struct {
	ID            uuid.UUID       `json:"id"`
	DocNo         string          `json:"docNo"`
	ContractID    uuid.UUID       `json:"contractId"`
	ContractDocNo string          `json:"contractDocNo"`
	ProjectCode   string          `json:"projectCode"`
	VendorName    string          `json:"vendorName"`
	Amount        decimal.Decimal `json:"amount"`
	Note          string          `json:"note"`
	Status        string          `json:"status"`
	CreatedBy     string          `json:"createdBy"`
	CreatedAt     time.Time       `json:"createdAt"`
	CreatorID     uuid.UUID       `json:"-"`
}

const releaseSQL = `
	SELECT x.id, x.doc_no, c.id, c.doc_no, p.code, v.name, x.amount, x.note, x.status, u.display_name, x.created_at, x.created_by
	FROM subcon.retention_releases x JOIN subcon.contracts c ON c.id = x.contract_id JOIN project.projects p ON p.id = x.project_id JOIN procurement.vendors v ON v.id = c.vendor_id JOIN iam.users u ON u.id = x.created_by`

type Release struct {
	ReleaseSummary
	WarrantyUntil *string             `json:"warrantyUntil"`
	Version       int                 `json:"version"`
	CanEdit       bool                `json:"canEdit"`
	Route         *approval.RouteView `json:"route"`
}

func (s *Service) GetRelease(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondRelease(w, r, http.StatusOK, id)
}

func (s *Service) respondRelease(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var d Release
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		list, err := db.List[ReleaseSummary](ctx, tx, releaseSQL+` WHERE x.id = $1`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return httpx.ErrNotFound
		}
		d.ReleaseSummary = list[0]
		if err := tx.QueryRow(ctx, `SELECT c.warranty_until::text, x.version FROM subcon.retention_releases x JOIN subcon.contracts c ON c.id = x.contract_id WHERE x.id = $1`, id).
			Scan(&d.WarrantyUntil, &d.Version); err != nil {
			return err
		}
		d.CanEdit = (d.Status == "DRAFT" || d.Status == "RETURNED") && d.CreatorID == u.ID
		d.Route, err = approval.LatestRoute(ctx, tx, docRetention, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, status, d)
}

type ReleaseInput struct {
	Amount  decimal.Decimal `json:"amount"`
	Note    string          `json:"note"`
	Version int             `json:"version"`
}

func readRelease(w http.ResponseWriter, r *http.Request) (id uuid.UUID, in ReleaseInput, err error) {
	if id, err = httpx.PathID(r, "id"); err != nil {
		return id, in, err
	}
	if err = httpx.Decode(w, r, &in); err != nil {
		return id, in, err
	}
	f := valid.Fields{}
	in.Note = strings.TrimSpace(in.Note)
	f.Check(len([]rune(in.Note)) <= 500, "note", "ข้อความยาวเกิน 500 ตัวอักษร")
	f.Check(in.Amount.Sign() > 0 && valid.Decimal(in.Amount, 2), "amount", "จำนวนเงินต้องมากกว่า 0 และมีทศนิยมไม่เกิน 2 ตำแหน่ง")
	return id, in, f.Err()
}

// checkRelease ล็อกสัญญาแล้วตรวจว่าครบกำหนดประกัน (TOA #12) และยอดไม่เกินเงินประกันที่ยังคืนได้ own คือยอดของใบนี้เองที่จองไว้แล้ว
func checkRelease(ctx context.Context, tx pgx.Tx, contract uuid.UUID, amount, own decimal.Decimal) (*lockedContract, error) {
	c, err := lockContract(ctx, tx, contract)
	if err != nil {
		return nil, err
	}
	if c.WarrantyUntil == nil || *c.WarrantyUntil > db.Today() {
		return nil, errWarranty
	}
	m, err := contractMoney(ctx, tx, contract)
	if err != nil {
		return nil, err
	}
	if free := m.RetentionFree.Add(own); amount.GreaterThan(free) {
		return nil, httpx.Invalid(map[string]string{"amount": "คืนได้ไม่เกิน " + free.StringFixed(2) + " บาท"})
	}
	return c, nil
}

// CreateRelease สร้างใบคืนเงินประกันจากหน้าสัญญา
func (s *Service) CreateRelease(w http.ResponseWriter, r *http.Request) error {
	contract, in, err := readRelease(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var id uuid.UUID
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		key := struct {
			Contract uuid.UUID
			ReleaseInput
		}{contract, in}
		id, err = idem.Create(ctx, tx, r, u.ID, key, func() (id uuid.UUID, err error) {
			c, err := checkRelease(ctx, tx, contract, in.Amount, decimal.Zero)
			if err != nil {
				return id, err
			}
			docNo, err := db.NextDocNo(ctx, tx, "RET")
			if err != nil {
				return id, err
			}
			if err := tx.QueryRow(ctx, `INSERT INTO subcon.retention_releases (doc_no, contract_id, project_id, amount, note, created_by) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
				docNo, contract, c.ProjectID, in.Amount, in.Note, u.ID).Scan(&id); err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docRetention, id.String(), map[string]any{"doc_no": docNo, "amount": in.Amount})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondRelease(w, r, http.StatusCreated, id)
}

type lockedRelease struct {
	ContractID, ProjectID, Creator uuid.UUID
	DocNo, Status                  string
	Amount                         decimal.Decimal
	Version                        int
}

func lockRelease(ctx context.Context, tx pgx.Tx, id uuid.UUID) (d lockedRelease, err error) {
	err = tx.QueryRow(ctx, `SELECT contract_id, project_id, created_by, doc_no, status, amount, version FROM subcon.retention_releases WHERE id = $1 FOR UPDATE`, id).
		Scan(&d.ContractID, &d.ProjectID, &d.Creator, &d.DocNo, &d.Status, &d.Amount, &d.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		err = httpx.ErrNotFound
	}
	return d, err
}

func draftRelease(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, version int) (lockedRelease, error) {
	d, err := lockRelease(ctx, tx, id)
	switch {
	case err != nil:
		return d, err
	case d.Creator != u.ID:
		return d, httpx.ErrForbidden
	case d.Version != version || d.Status != "DRAFT" && d.Status != "RETURNED":
		return d, httpx.ErrConflict
	}
	return d, nil
}

func (s *Service) UpdateRelease(w http.ResponseWriter, r *http.Request) error {
	id, in, err := readRelease(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		d, err := draftRelease(ctx, tx, u, id, in.Version)
		if err != nil {
			return err
		}
		if _, err := checkRelease(ctx, tx, d.ContractID, in.Amount, d.Amount); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE subcon.retention_releases SET amount = $2, note = $3, version = version + 1 WHERE id = $1`, id, in.Amount, in.Note); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docRetention, id.String(), map[string]any{"doc_no": d.DocNo, "amount": in.Amount})
	})
	if err != nil {
		return err
	}
	return s.respondRelease(w, r, http.StatusOK, id)
}

func (s *Service) SubmitRelease(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		d, err := draftRelease(ctx, tx, u, id, version)
		if err != nil {
			return err
		}
		c, err := checkRelease(ctx, tx, d.ContractID, d.Amount, d.Amount)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE subcon.retention_releases SET status = 'PENDING_APPROVAL', version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docRetention, DocID: id, DocNo: d.DocNo, Title: "คืนเงินประกันผลงาน " + c.Vendor + " ตาม " + c.DocNo, Variant: "ANY",
			ProjectID: &d.ProjectID, Amount: d.Amount, RoutedAmount: d.Amount, CreatedBy: u.ID})
	})
	if err != nil {
		return err
	}
	return s.respondRelease(w, r, http.StatusOK, id)
}

// onRetentionDecided ตั้งเจ้าหนี้เงินประกัน งบไม่เปลี่ยนเพราะลงต้นทุนเต็มมูลค่างวดไปแล้วตอนรับรอง
func (s *Service) onRetentionDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, actor uuid.UUID) error {
	d, err := lockRelease(ctx, tx, id)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE subcon.retention_releases SET status = $2, version = version + 1 WHERE id = $1`, id, outcome); err != nil || outcome != approval.Approved {
		return err
	}
	today := db.Today()
	posting, err := finance.PostingDate(ctx, tx, today)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO finance.ap_invoices (vendor_id, project_id, invoice_no, retention_release_id, net_amount, document_date, posting_date, due_date, match_status, created_by)
		SELECT c.vendor_id, c.project_id, $2, $3, $4, $5, $6, $5, 'MATCHED', $7 FROM subcon.contracts c WHERE c.id = $1`, d.ContractID, d.DocNo, id, d.Amount, today, posting, actor)
	return err
}
