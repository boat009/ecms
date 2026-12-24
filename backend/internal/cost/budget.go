// Package cost ดูแลงบประมาณ 3 ถัง (Committed, Uninstalled, Actual) ต่อโครงการและ WBS
package cost

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
)

type Budget struct {
	WBSCode     string          `json:"wbsCode"`
	WBSName     string          `json:"wbsName"`
	Control     decimal.Decimal `json:"control"`
	Committed   decimal.Decimal `json:"committed"`
	Uninstalled decimal.Decimal `json:"uninstalled"`
	Actual      decimal.Decimal `json:"actual"`
}

// Remaining = Control Budget - (Committed + Uninstalled + Actual)
func (b Budget) Remaining() decimal.Decimal {
	return b.Control.Sub(b.Committed).Sub(b.Uninstalled).Sub(b.Actual)
}

// Lock ล็อกแถวงบของ WBS จนจบ transaction เพื่อไม่ให้เอกสารสองใบใช้ยอดคงเหลือก้อนเดียวกัน
func Lock(ctx context.Context, tx pgx.Tx, projectID, wbsID uuid.UUID) (Budget, error) {
	var b Budget
	err := tx.QueryRow(ctx, `
		SELECT w.code, w.name_th, b.control_budget, b.committed, b.uninstalled, b.actual
		FROM cost.project_budgets b JOIN project.wbs_codes w ON w.id = b.wbs_id
		WHERE b.project_id = $1 AND b.wbs_id = $2 FOR UPDATE OF b`, projectID, wbsID).
		Scan(&b.WBSCode, &b.WBSName, &b.Control, &b.Committed, &b.Uninstalled, &b.Actual)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, errNoBudget()
	}
	return b, err
}

type Service struct {
	db        *db.DB
	approvals *approval.Service
}

func NewService(d *db.DB, a *approval.Service) *Service {
	s := &Service{db: d, approvals: a}
	a.Handle(docBOQ, s.onBOQDecided)
	a.Handle(docHQBudget, s.onHQBudgetDecided)
	a.Handle(docVO, s.onVODecided)
	a.Handle(docVOClaim, s.onClaimDecided)
	a.Handle(docRework, s.onReworkDecided)
	a.Handle(docTransfer, s.onTransferDecided)
	a.Handle(docEAC, s.onEACDecided)
	return s
}

func (s *Service) ListBudgets(w http.ResponseWriter, r *http.Request) error {
	projectID, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	u := auth.Current(r.Context())
	if u.HidesCost || !u.Can("boq", "READ") {
		return httpx.ErrForbidden
	}
	type view struct {
		Budget
		Remaining decimal.Decimal `json:"remaining"`
	}
	out := []view{}
	err = s.db.InTx(r.Context(), u.Scope, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT w.code, w.name_th, b.control_budget, b.committed, b.uninstalled, b.actual
			FROM cost.project_budgets b JOIN project.wbs_codes w ON w.id = b.wbs_id WHERE b.project_id = $1 ORDER BY w.code`, projectID)
		if err != nil {
			return err
		}
		budgets, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Budget])
		for _, b := range budgets {
			out = append(out, view{b, b.Remaining()})
		}
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}
