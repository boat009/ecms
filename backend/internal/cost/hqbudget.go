package cost

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/valid"
)

const docHQBudget = "HQ_INVENTORY_BUDGET"

type HQBudget struct {
	ID        uuid.UUID       `json:"id"`
	Year      int             `json:"year"`
	Amount    decimal.Decimal `json:"amount"`
	Consumed  decimal.Decimal `json:"consumed"`
	Remaining decimal.Decimal `json:"remaining"`
	Status    string          `json:"status"`
	CreatedBy string          `json:"createdBy"`
	CreatedAt time.Time       `json:"createdAt"`
	Version   int             `json:"version"`
	CreatorID uuid.UUID       `json:"-"`
}

type HQBudgetDetail struct {
	HQBudget
	CanEdit bool                `json:"canEdit"`
	Route   *approval.RouteView `json:"route"`
}

const hqBudgetSQL = `
	SELECT b.id, b.year, b.amount, b.consumed, b.amount - b.consumed, b.status, u.display_name, b.created_at, b.version, b.created_by
	FROM cost.hq_inventory_budgets b JOIN iam.users u ON u.id = b.created_by`

func (s *Service) ListHQBudgets(w http.ResponseWriter, r *http.Request) error {
	var out []HQBudget
	err := s.db.InTx(r.Context(), db.Scope{}, func(tx pgx.Tx) (err error) {
		out, err = db.List[HQBudget](r.Context(), tx, hqBudgetSQL+` ORDER BY b.year DESC`)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

func (s *Service) GetHQBudget(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondHQBudget(w, r, http.StatusOK, id)
}

func (s *Service) respondHQBudget(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var out HQBudgetDetail
	err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) error {
		list, err := db.List[HQBudget](ctx, tx, hqBudgetSQL+` WHERE b.id = $1`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return httpx.ErrNotFound
		}
		out.HQBudget = list[0]
		out.Route, err = approval.LatestRoute(ctx, tx, docHQBudget, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	out.CanEdit = out.CreatorID == u.ID && hqBudgetEditable(out.Status)
	return httpx.JSON(w, status, out)
}

func hqBudgetEditable(status string) bool {
	return status == "DRAFT" || status == "RETURNED" || status == "REJECTED"
}

type HQBudgetInput struct {
	Year    int             `json:"year"`
	Amount  decimal.Decimal `json:"amount"`
	Version int             `json:"version"`
}

func (in HQBudgetInput) validate() error {
	f := valid.Fields{}
	year := time.Now().In(db.Bangkok).Year()
	f.Check(in.Year >= year && in.Year <= year+5, "year", "เลือกได้ตั้งแต่ปีปัจจุบันถึง 5 ปีข้างหน้า")
	f.Check(in.Amount.Sign() > 0 && valid.Decimal(in.Amount, 2), "amount", "งบต้องมากกว่า 0 และมีทศนิยมไม่เกิน 2 ตำแหน่ง")
	return f.Err()
}

func (s *Service) CreateHQBudget(w http.ResponseWriter, r *http.Request) error {
	var in HQBudgetInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var id uuid.UUID
	err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (id uuid.UUID, err error) {
			err = tx.QueryRow(ctx, `INSERT INTO cost.hq_inventory_budgets (year, amount, created_by) VALUES ($1, $2, $3) RETURNING id`, in.Year, in.Amount, u.ID).Scan(&id)
			if db.Violates(err, "hq_inventory_budgets_year_key") {
				return id, errBudgetYear
			}
			if err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docHQBudget, id.String(), map[string]any{"year": in.Year, "amount": in.Amount})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondHQBudget(w, r, http.StatusCreated, id)
}

var errBudgetYear = httpx.Invalid(map[string]string{"year": "ปีนี้มีงบคลังกลางแล้ว"})

func lockHQBudget(ctx context.Context, tx pgx.Tx, id, user uuid.UUID, version int) (year int, amount decimal.Decimal, err error) {
	var status string
	var creator uuid.UUID
	var current int
	err = tx.QueryRow(ctx, `SELECT year, amount, status, created_by, version FROM cost.hq_inventory_budgets WHERE id = $1 FOR UPDATE`, id).
		Scan(&year, &amount, &status, &creator, &current)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		err = httpx.ErrNotFound
	case err != nil:
	case creator != user:
		err = httpx.ErrForbidden
	case current != version || !hqBudgetEditable(status):
		err = httpx.ErrConflict
	}
	return year, amount, err
}

func (s *Service) UpdateHQBudget(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in HQBudgetInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) error {
		if _, _, err := lockHQBudget(ctx, tx, id, u.ID, in.Version); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE cost.hq_inventory_budgets SET year = $2, amount = $3, status = CASE status WHEN 'REJECTED' THEN 'DRAFT' ELSE status END, version = version + 1 WHERE id = $1`, id, in.Year, in.Amount)
		if db.Violates(err, "hq_inventory_budgets_year_key") {
			return errBudgetYear
		}
		if err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docHQBudget, id.String(), map[string]any{"year": in.Year, "amount": in.Amount})
	})
	if err != nil {
		return err
	}
	return s.respondHQBudget(w, r, http.StatusOK, id)
}

func (s *Service) SubmitHQBudget(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) error {
		year, amount, err := lockHQBudget(ctx, tx, id, u.ID, version)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE cost.hq_inventory_budgets SET status = 'PENDING_APPROVAL', version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docHQBudget, DocID: id, DocNo: fmt.Sprintf("HQB-%d", year),
			Title: fmt.Sprintf("งบคลังกลางประจำปี %d", year+543), Variant: "ANY", Amount: amount, RoutedAmount: amount, CreatedBy: u.ID})
	})
	if err != nil {
		return err
	}
	return s.respondHQBudget(w, r, http.StatusOK, id)
}

func (s *Service) onHQBudgetDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, _ uuid.UUID) error {
	_, err := tx.Exec(ctx, `UPDATE cost.hq_inventory_budgets SET status = $2, version = version + 1 WHERE id = $1`, id, outcome)
	return err
}

// CurrentHQBudget คืนงบคลังกลางที่อนุมัติแล้วของปีปัจจุบัน
func CurrentHQBudget(ctx context.Context, tx pgx.Tx) (uuid.UUID, error) {
	year := time.Now().In(db.Bangkok).Year()
	var id uuid.UUID
	err := tx.QueryRow(ctx, `SELECT id FROM cost.hq_inventory_budgets WHERE year = $1 AND status = 'APPROVED'`, year).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return id, httpx.NewError(http.StatusUnprocessableEntity, "NO_HQ_BUDGET", fmt.Sprintf("ยังไม่มีงบคลังกลางปี %d ที่อนุมัติแล้ว", year+543))
	}
	return id, err
}

// LockHQRemaining ล็อกงบคลังกลางและคืนยอดคงเหลือ
func LockHQRemaining(ctx context.Context, tx pgx.Tx, id uuid.UUID) (remaining decimal.Decimal, err error) {
	err = tx.QueryRow(ctx, `SELECT amount - consumed FROM cost.hq_inventory_budgets WHERE id = $1 FOR UPDATE`, id).Scan(&remaining)
	return remaining, err
}

func ConsumeHQ(ctx context.Context, tx pgx.Tx, id uuid.UUID, delta decimal.Decimal) error {
	_, err := tx.Exec(ctx, `UPDATE cost.hq_inventory_budgets SET consumed = consumed + $2 WHERE id = $1`, id, delta)
	return err
}
