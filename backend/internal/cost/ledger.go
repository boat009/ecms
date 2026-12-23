package cost

import (
	"context"
	"errors"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/platform/httpx"
)

// Entry คือการเปลี่ยนยอด 3 ถังหนึ่งครั้ง Event ต้องไม่ซ้ำในเอกสารเดียวกัน จึงใช้กันการลงซ้ำได้
type Entry struct {
	ProjectID, WBSID uuid.UUID
	Event            string
	SourceType       string
	SourceID         uuid.UUID
	Committed        decimal.Decimal
	Uninstalled      decimal.Decimal
	Actual           decimal.Decimal
	ExcludeFromPOC   bool
	DocumentDate     string
	PostingDate      string
	By               uuid.UUID
}

// Post เปลี่ยนยอดงบพร้อมเขียน budget_ledger และคืนงบคงเหลือหลังเปลี่ยน
func Post(ctx context.Context, tx pgx.Tx, e Entry) (remaining decimal.Decimal, err error) {
	err = tx.QueryRow(ctx, `
		UPDATE cost.project_budgets SET committed = committed + $3, uninstalled = uninstalled + $4, actual = actual + $5
		WHERE project_id = $1 AND wbs_id = $2 RETURNING control_budget - committed - uninstalled - actual`,
		e.ProjectID, e.WBSID, e.Committed, e.Uninstalled, e.Actual).Scan(&remaining)
	if errors.Is(err, pgx.ErrNoRows) {
		return remaining, errNoBudget()
	}
	if err != nil || e.Committed.IsZero() && e.Uninstalled.IsZero() && e.Actual.IsZero() {
		return remaining, err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO cost.budget_ledger (project_id, wbs_id, event, source_type, source_id, delta_committed, delta_uninstalled, delta_actual, exclude_from_poc, document_date, posting_date, created_by)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)`,
		e.ProjectID, e.WBSID, e.Event, e.SourceType, e.SourceID, e.Committed, e.Uninstalled, e.Actual, e.ExcludeFromPOC, e.DocumentDate, e.PostingDate, e.By)
	return remaining, err
}

func errNoBudget() *httpx.Error {
	return httpx.Invalid(map[string]string{"wbsId": "WBS นี้ยังไม่มี Control Budget ในโครงการ"})
}

// ErrOverBudget ใช้กับเอกสารที่ TOA ไม่มีเส้นทางเกินงบ เช่น PO และการโอนข้ามไซต์ (SDS หมวด 8 ข้อ 2)
var ErrOverBudget = httpx.NewError(http.StatusUnprocessableEntity, "OVER_BUDGET", "งบคงเหลือไม่พอ โปรดโอนงบหรือขออนุมัติใบขอซื้อแบบเกินงบก่อน")
