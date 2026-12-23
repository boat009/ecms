// Package app ประกอบโมดูลทั้งหมดเป็น HTTP handler เดียว
package app

import (
	"context"
	"net/http"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/cost"
	"ecms/backend/internal/inventory"
	"ecms/backend/internal/platform/blob"
	"ecms/backend/internal/platform/config"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/procurement"
	"ecms/backend/internal/project"
	"ecms/backend/internal/schedule"
)

func New(ctx context.Context, cfg config.Config, d *db.DB) (http.Handler, error) {
	authn := auth.NewService(d, cfg.Env != config.Development)
	approvals := approval.NewService(d)
	projects := project.NewService(d, approvals)
	costs := cost.NewService(d, approvals)
	items := inventory.NewService(d, approvals)
	files, err := blob.Open(cfg.Storage)
	if err != nil {
		return nil, err
	}
	purchasing := procurement.NewService(d, approvals, cfg.DataKeys, files)
	plans := schedule.NewService(d, approvals, files)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if err := d.Pool.Ping(r.Context()); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})

	if cfg.DevLogin {
		mux.Handle("GET /api/v1/auth/dev-users", httpx.HandlerFunc(authn.DevUsers))
		mux.Handle("POST /api/v1/auth/dev-login", httpx.HandlerFunc(authn.DevLogin))
	} else {
		oidc, err := auth.NewOIDC(ctx, authn, cfg.OIDC, cfg.PublicURL)
		if err != nil {
			return nil, err
		}
		mux.Handle("GET /api/v1/auth/login", httpx.HandlerFunc(oidc.Login))
		mux.Handle("GET /api/v1/auth/callback", httpx.HandlerFunc(oidc.Callback))
	}
	mux.Handle("POST /api/v1/auth/mobile/token", httpx.HandlerFunc(authn.MobileToken))
	mux.Handle("POST /api/v1/auth/mobile/unlock", httpx.HandlerFunc(authn.MobileUnlock))
	mux.Handle("POST /api/v1/auth/logout", authn.Require(authn.Logout))
	mux.Handle("GET /api/v1/me", authn.Require(authn.Me))

	mux.Handle("GET /api/v1/projects", authn.Require(projects.List))
	mux.Handle("POST /api/v1/projects", authn.RequirePermission("project", "CREATE", projects.Create))
	mux.Handle("GET /api/v1/projects/{id}", authn.Require(projects.Get))
	mux.Handle("PUT /api/v1/projects/{id}", authn.RequirePermission("project", "UPDATE", projects.Update))
	mux.Handle("PUT /api/v1/projects/{id}/pm", authn.RequirePermission("project", "UPDATE", projects.AssignPM))
	mux.Handle("GET /api/v1/project-leads", authn.RequirePermission("project", "UPDATE", projects.Leads))
	mux.Handle("GET /api/v1/projects/{id}/team", authn.Require(projects.GetTeam))
	mux.Handle("POST /api/v1/projects/{id}/team", authn.Require(projects.AddMember))
	mux.Handle("DELETE /api/v1/projects/{id}/team/{userId}/{role}", authn.Require(projects.RemoveMember))
	mux.Handle("GET /api/v1/projects/{id}/wbs", authn.Require(projects.ListWBS))
	mux.Handle("GET /api/v1/projects/{id}/budgets", authn.Require(costs.ListBudgets))
	mux.Handle("GET /api/v1/items", authn.RequirePermission("item", "READ", items.ListItems))

	mux.Handle("POST /api/v1/items", authn.RequirePermission("item", "CREATE", items.CreateItem))
	mux.Handle("GET /api/v1/items/{id}", authn.RequirePermission("item", "READ", items.GetItem))
	mux.Handle("PUT /api/v1/items/{id}", authn.RequirePermission("item", "UPDATE", items.UpdateItem))
	mux.Handle("POST /api/v1/items/{id}/submit", authn.RequirePermission("item", "UPDATE", items.SubmitItem))

	mux.Handle("GET /api/v1/wbs-codes", authn.Require(projects.ListWBSCodes))
	mux.Handle("POST /api/v1/wbs-codes", authn.RequirePermission("wbs", "CREATE", projects.CreateWBSCode))
	mux.Handle("PUT /api/v1/wbs-codes/{id}", authn.RequirePermission("wbs", "UPDATE", projects.UpdateWBSCode))

	mux.Handle("GET /api/v1/contracts", authn.RequirePermission("contract", "READ", projects.ListContracts))
	mux.Handle("POST /api/v1/contracts", authn.RequirePermission("contract", "CREATE", projects.CreateContract))
	mux.Handle("GET /api/v1/contracts/{id}", authn.RequirePermission("contract", "READ", projects.GetContract))
	mux.Handle("PUT /api/v1/contracts/{id}", authn.RequirePermission("contract", "UPDATE", projects.UpdateContract))
	mux.Handle("POST /api/v1/contracts/{id}/submit", authn.RequirePermission("contract", "UPDATE", projects.SubmitContract))

	mux.Handle("GET /api/v1/boqs", authn.RequirePermission("boq", "READ", costs.ListBOQs))
	mux.Handle("POST /api/v1/boqs", authn.RequirePermission("boq", "CREATE", costs.CreateBOQ))
	mux.Handle("GET /api/v1/boqs/template", authn.RequirePermission("boq", "CREATE", costs.BOQTemplate))
	mux.Handle("POST /api/v1/boqs/parse", authn.RequirePermission("boq", "CREATE", costs.ParseBOQ))
	mux.Handle("GET /api/v1/boqs/{id}", authn.RequirePermission("boq", "READ", costs.GetBOQ))
	mux.Handle("PUT /api/v1/boqs/{id}", authn.RequirePermission("boq", "UPDATE", costs.UpdateBOQ))
	mux.Handle("POST /api/v1/boqs/{id}/submit", authn.RequirePermission("boq", "UPDATE", costs.SubmitBOQ))
	mux.Handle("GET /api/v1/projects/{id}/boq-items", authn.RequirePermission("site_pr", "READ", purchasing.ListBOQItems))

	mux.Handle("GET /api/v1/timeline", httpx.Gzip(authn.RequirePermission("timeline", "READ", plans.Timeline)))
	mux.Handle("GET /api/v1/schedule-baselines", authn.RequirePermission("timeline", "READ", plans.ListBaselines))
	mux.Handle("POST /api/v1/schedule-baselines", authn.RequirePermission("timeline", "CREATE", plans.CreateBaseline))
	mux.Handle("GET /api/v1/schedule-baselines/template", authn.RequirePermission("timeline", "CREATE", plans.PlanTemplate))
	mux.Handle("POST /api/v1/schedule-baselines/parse", authn.RequirePermission("timeline", "CREATE", plans.ParsePlan))
	mux.Handle("GET /api/v1/schedule-baselines/{id}", authn.RequirePermission("timeline", "READ", plans.GetBaseline))
	mux.Handle("PUT /api/v1/schedule-baselines/{id}", authn.RequirePermission("timeline", "UPDATE", plans.UpdateBaseline))
	mux.Handle("POST /api/v1/schedule-baselines/{id}/submit", authn.RequirePermission("timeline", "UPDATE", plans.SubmitBaseline))
	mux.Handle("GET /api/v1/daily-reports", authn.RequirePermission("timeline", "READ", plans.ListReports))
	mux.Handle("POST /api/v1/daily-reports", authn.RequirePermission("timeline", "CREATE", plans.CreateReport))
	mux.Handle("GET /api/v1/daily-reports/{id}", authn.RequirePermission("timeline", "READ", plans.GetReport))
	mux.Handle("PUT /api/v1/daily-reports/{id}", authn.RequirePermission("timeline", "UPDATE", plans.UpdateReport))
	mux.Handle("POST /api/v1/daily-reports/{id}/submit", authn.RequirePermission("timeline", "UPDATE", plans.SubmitReport))
	mux.Handle("GET /api/v1/daily-reports/{id}/photos/{photoId}", authn.RequirePermission("timeline", "READ", plans.GetPhoto))
	mux.Handle("PUT /api/v1/daily-reports/{id}/photos/{photoId}", authn.RequirePermission("timeline", "UPDATE", plans.PutPhoto))
	mux.Handle("DELETE /api/v1/daily-reports/{id}/photos/{photoId}", authn.RequirePermission("timeline", "UPDATE", plans.DeletePhoto))

	mux.Handle("GET /api/v1/vendors", authn.Require(purchasing.ListVendors))
	mux.Handle("POST /api/v1/vendors", authn.RequirePermission("vendor", "CREATE", purchasing.CreateVendor))
	mux.Handle("GET /api/v1/vendors/{id}", authn.Require(purchasing.GetVendor))
	mux.Handle("PUT /api/v1/vendors/{id}", authn.RequirePermission("vendor", "UPDATE", purchasing.UpdateVendor))
	mux.Handle("POST /api/v1/vendors/{id}/submit", authn.RequirePermission("vendor", "UPDATE", purchasing.SubmitVendor))
	mux.Handle("PUT /api/v1/vendors/{id}/bank-account", authn.RequirePermission("vendor", "UPDATE", purchasing.ChangeBank))

	mux.Handle("GET /api/v1/approvals", authn.Require(approvals.Inbox))
	mux.Handle("POST /api/v1/approvals/{id}/decision", authn.Require(approvals.PostDecision))

	mux.Handle("GET /api/v1/purchase-requisitions", authn.RequirePermission("site_pr", "READ", purchasing.List))
	mux.Handle("POST /api/v1/purchase-requisitions", authn.RequirePermission("site_pr", "CREATE", purchasing.Create))
	mux.Handle("GET /api/v1/purchase-requisitions/{id}", authn.RequirePermission("site_pr", "READ", purchasing.Get))
	mux.Handle("PUT /api/v1/purchase-requisitions/{id}", authn.RequirePermission("site_pr", "UPDATE", purchasing.Update))
	mux.Handle("POST /api/v1/purchase-requisitions/{id}/submit", authn.RequirePermission("site_pr", "UPDATE", purchasing.Submit))

	mux.Handle("GET /api/v1/hq-budgets", authn.RequirePermission("hq_budget", "READ", costs.ListHQBudgets))
	mux.Handle("POST /api/v1/hq-budgets", authn.RequirePermission("hq_budget", "CREATE", costs.CreateHQBudget))
	mux.Handle("GET /api/v1/hq-budgets/{id}", authn.RequirePermission("hq_budget", "READ", costs.GetHQBudget))
	mux.Handle("PUT /api/v1/hq-budgets/{id}", authn.RequirePermission("hq_budget", "UPDATE", costs.UpdateHQBudget))
	mux.Handle("POST /api/v1/hq-budgets/{id}/submit", authn.RequirePermission("hq_budget", "UPDATE", costs.SubmitHQBudget))

	mux.Handle("GET /api/v1/hq-requisitions", authn.RequirePermission("hq_pr", "READ", purchasing.ListHQ))
	mux.Handle("POST /api/v1/hq-requisitions", authn.RequirePermission("hq_pr", "CREATE", purchasing.CreateHQ))
	mux.Handle("GET /api/v1/hq-requisitions/{id}", authn.RequirePermission("hq_pr", "READ", purchasing.GetHQ))
	mux.Handle("PUT /api/v1/hq-requisitions/{id}", authn.RequirePermission("hq_pr", "UPDATE", purchasing.UpdateHQ))
	mux.Handle("POST /api/v1/hq-requisitions/{id}/submit", authn.RequirePermission("hq_pr", "UPDATE", purchasing.SubmitHQ))

	mux.Handle("GET /api/v1/purchase-orders", authn.RequirePermission("po", "READ", purchasing.ListOrders))
	mux.Handle("POST /api/v1/purchase-orders", authn.RequirePermission("po", "CREATE", purchasing.CreateOrder))
	mux.Handle("GET /api/v1/purchase-orders/orderable-requisitions", authn.RequirePermission("po", "CREATE", purchasing.ListOrderable))
	mux.Handle("GET /api/v1/purchase-orders/sellers", authn.RequirePermission("po", "CREATE", purchasing.ListSellers))
	mux.Handle("GET /api/v1/purchase-orders/{id}", authn.RequirePermission("po", "READ", purchasing.GetOrder))
	mux.Handle("PUT /api/v1/purchase-orders/{id}", authn.RequirePermission("po", "UPDATE", purchasing.UpdateOrder))
	mux.Handle("POST /api/v1/purchase-orders/{id}/submit", authn.RequirePermission("po", "UPDATE", purchasing.SubmitOrder))
	mux.Handle("POST /api/v1/purchase-orders/{id}/amend", authn.RequirePermission("po", "UPDATE", purchasing.AmendOrder))
	mux.Handle("POST /api/v1/purchase-orders/{id}/cancel", authn.RequirePermission("po", "UPDATE", purchasing.CancelOrder))
	mux.Handle("POST /api/v1/purchase-orders/{id}/void", authn.RequirePermission("po", "VOID", purchasing.VoidOrder))
	mux.Handle("POST /api/v1/purchase-orders/{id}/short-close", authn.RequirePermission("po", "VOID", purchasing.ShortCloseOrder))

	// ผู้รับของกำหนดด้วยบทบาทตาม SOD-02 จึงตรวจใน handler
	mux.Handle("GET /api/v1/goods-receipts", authn.RequirePermission("gr", "READ", purchasing.ListReceipts))
	mux.Handle("POST /api/v1/goods-receipts", authn.RequirePermission("gr", "READ", purchasing.CreateReceipt))
	mux.Handle("GET /api/v1/goods-receipts/receivable-orders", authn.RequirePermission("gr", "READ", purchasing.ListReceivable))
	mux.Handle("GET /api/v1/goods-receipts/{id}", authn.RequirePermission("gr", "READ", purchasing.GetReceipt))
	mux.Handle("GET /api/v1/goods-receipts/{id}/photos/{photoId}", authn.RequirePermission("gr", "READ", purchasing.GetReceiptPhoto))
	mux.Handle("PUT /api/v1/goods-receipts/{id}/photos/{photoId}", authn.RequirePermission("gr", "READ", purchasing.PutReceiptPhoto))
	mux.Handle("POST /api/v1/goods-receipts/{id}/exceptions/{exceptionId}/resolve", authn.RequirePermission("gr", "READ", purchasing.ResolveException))

	mux.Handle("GET /api/v1/warehouses", authn.RequirePermission("stock", "READ", items.ListWarehouses))
	mux.Handle("GET /api/v1/stock", authn.RequirePermission("stock", "READ", items.ListStock))
	mux.Handle("GET /api/v1/stock/movements", authn.RequirePermission("stock", "READ", items.ListMovements))
	mux.Handle("GET /api/v1/stock/aging", authn.RequirePermission("stock", "READ", items.Aging))
	mux.Handle("PUT /api/v1/stock/reorder-level", authn.RequirePermission("stock", "READ", items.SetReorderLevel))

	mux.Handle("GET /api/v1/material-requisitions", authn.RequirePermission("stock", "READ", items.ListMRs))
	mux.Handle("POST /api/v1/material-requisitions", authn.RequirePermission("stock", "CREATE", items.CreateMR))
	mux.Handle("GET /api/v1/material-requisitions/{id}", authn.RequirePermission("stock", "READ", items.GetMR))
	mux.Handle("PUT /api/v1/material-requisitions/{id}", authn.RequirePermission("stock", "CREATE", items.UpdateMR))
	mux.Handle("POST /api/v1/material-requisitions/{id}/submit", authn.RequirePermission("stock", "CREATE", items.SubmitMR))
	mux.Handle("POST /api/v1/material-requisitions/{id}/cancel", authn.RequirePermission("stock", "CREATE", items.CancelMR))
	mux.Handle("POST /api/v1/material-requisitions/{id}/ship", authn.RequirePermission("stock", "UPDATE", items.ShipMR))

	mux.Handle("GET /api/v1/transfers", authn.RequirePermission("stock", "READ", items.ListTransfers))
	mux.Handle("POST /api/v1/transfers", authn.RequirePermission("stock", "CREATE", items.CreateTransfer))
	mux.Handle("GET /api/v1/transfers/destinations", authn.RequirePermission("stock", "CREATE", items.ListDestinations))
	mux.Handle("GET /api/v1/transfers/in-transit", authn.RequirePermission("stock", "READ", items.ListInTransit))
	mux.Handle("GET /api/v1/transfers/discrepancies", authn.RequirePermission("stock", "READ", items.ListDiscrepancies))
	mux.Handle("GET /api/v1/transfers/{id}", authn.RequirePermission("stock", "READ", items.GetTransfer))
	mux.Handle("PUT /api/v1/transfers/{id}", authn.RequirePermission("stock", "CREATE", items.UpdateTransfer))
	mux.Handle("POST /api/v1/transfers/{id}/inspection", authn.RequirePermission("stock", "CREATE", items.InspectTransfer))
	mux.Handle("POST /api/v1/transfers/{id}/submit", authn.RequirePermission("stock", "CREATE", items.SubmitTransfer))
	mux.Handle("POST /api/v1/transfers/{id}/cancel", authn.RequirePermission("stock", "CREATE", items.CancelTransfer))
	mux.Handle("POST /api/v1/transfers/{id}/ship", authn.RequirePermission("stock", "UPDATE", items.ShipTransfer))
	mux.Handle("POST /api/v1/transfers/{id}/receive", authn.RequirePermission("stock", "READ", items.ReceiveTransfer))

	mux.Handle("GET /api/v1/material-issues", authn.RequirePermission("stock", "READ", items.ListIssues))
	mux.Handle("POST /api/v1/material-issues", authn.RequirePermission("stock", "UPDATE", items.CreateIssue))

	mux.Handle("GET /api/v1/stock-counts", authn.RequirePermission("stock", "READ", items.ListCounts))
	mux.Handle("POST /api/v1/stock-counts", authn.RequirePermission("stock", "UPDATE", items.CreateCount))
	mux.Handle("GET /api/v1/stock-counts/witnesses", authn.RequirePermission("stock", "UPDATE", items.ListWitnesses))
	mux.Handle("GET /api/v1/stock-counts/{id}", authn.RequirePermission("stock", "READ", items.GetCount))
	mux.Handle("PUT /api/v1/stock-counts/{id}", authn.RequirePermission("stock", "UPDATE", items.SaveCount))
	mux.Handle("POST /api/v1/stock-counts/{id}/confirm", authn.RequirePermission("stock", "READ", items.ConfirmCount))
	mux.Handle("POST /api/v1/stock-counts/{id}/reject", authn.RequirePermission("stock", "READ", items.RejectCount))
	mux.Handle("POST /api/v1/stock-counts/{id}/cancel", authn.RequirePermission("stock", "READ", items.CancelCount))

	mux.Handle("GET /api/v1/stock-adjustments", authn.RequirePermission("stock", "READ", items.ListAdjustments))
	mux.Handle("POST /api/v1/stock-adjustments", authn.RequirePermission("stock", "READ", items.CreateAdjustment))
	mux.Handle("GET /api/v1/stock-adjustments/{id}", authn.RequirePermission("stock", "READ", items.GetAdjustment))
	mux.Handle("PUT /api/v1/stock-adjustments/{id}", authn.RequirePermission("stock", "READ", items.UpdateAdjustment))
	mux.Handle("POST /api/v1/stock-adjustments/{id}/submit", authn.RequirePermission("stock", "READ", items.SubmitAdjustment))

	// กัน CSRF ด้วย Sec-Fetch-Site / Origin คู่กับ cookie แบบ SameSite=Lax
	return httpx.Middleware(http.NewCrossOriginProtection().Handler(mux)), nil
}
