// Package app ประกอบโมดูลทั้งหมดเป็น HTTP handler เดียว
package app

import (
	"context"
	"net/http"

	"ecms/backend/internal/accounting"
	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/cost"
	"ecms/backend/internal/gl"
	"ecms/backend/internal/home"
	"ecms/backend/internal/integration"
	"ecms/backend/internal/inventory"
	"ecms/backend/internal/oversight"
	"ecms/backend/internal/platform/blob"
	"ecms/backend/internal/platform/config"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/procurement"
	"ecms/backend/internal/project"
	"ecms/backend/internal/reporting"
	"ecms/backend/internal/schedule"
	"ecms/backend/internal/settings"
	"ecms/backend/internal/site"
	"ecms/backend/internal/subcon"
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
	subcons := subcon.NewService(d, approvals)
	sites := site.NewService(d, approvals, files, cfg.DataKeys)
	books := accounting.NewService(d, approvals, files, cfg.DataKeys, cfg.External.ETax)
	ledger := gl.NewService(d, cfg.External.ERP)
	feeds := integration.NewService(d, cfg.DataKeys, cfg.External)
	reports := reporting.NewService(d)
	watch := oversight.NewService(d)
	front := home.NewService(d)
	admin := settings.NewService(d, approvals)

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

	mux.Handle("GET /api/v1/home", authn.Require(front.Home))
	mux.Handle("GET /api/v1/my-documents", authn.Require(front.MyDocuments))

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

	mux.Handle("GET /api/v1/guarantees", authn.RequirePermission("contract", "READ", projects.ListGuarantees))
	mux.Handle("PUT /api/v1/guarantees/{id}", authn.RequirePermission("contract", "UPDATE", projects.UpdateGuarantee))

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

	// PM มีสิทธิ์สร้างอย่างเดียวและเห็นเฉพาะใบของตนเอง (SRS 4.1) จึงตรวจสิทธิ์อ่านใน handler
	mux.Handle("GET /api/v1/subcontracts", authn.Require(subcons.ListContracts))
	mux.Handle("POST /api/v1/subcontracts", authn.RequirePermission("subcon_contract", "CREATE", subcons.CreateContract))
	mux.Handle("GET /api/v1/subcontracts/contractors", authn.RequirePermission("subcon_contract", "CREATE", subcons.ListContractors))
	mux.Handle("GET /api/v1/subcontracts/billable", authn.RequirePermission("subcon_ipc", "CREATE", subcons.ListBillable))
	mux.Handle("GET /api/v1/subcontracts/{id}", authn.Require(subcons.GetContract))
	mux.Handle("PUT /api/v1/subcontracts/{id}", authn.RequirePermission("subcon_contract", "CREATE", subcons.UpdateContract))
	mux.Handle("POST /api/v1/subcontracts/{id}/submit", authn.RequirePermission("subcon_contract", "UPDATE", subcons.SubmitContract))
	mux.Handle("POST /api/v1/subcontracts/{id}/amend", authn.RequirePermission("subcon_contract", "UPDATE", subcons.AmendContract))
	mux.Handle("POST /api/v1/subcontracts/{id}/cancel", authn.RequirePermission("subcon_contract", "CREATE", subcons.CancelContract))
	mux.Handle("POST /api/v1/subcontracts/{id}/void", authn.RequirePermission("subcon_contract", "VOID", subcons.VoidContract))
	mux.Handle("POST /api/v1/subcontracts/{id}/short-close", authn.RequirePermission("subcon_contract", "VOID", subcons.ShortCloseContract))
	mux.Handle("POST /api/v1/subcontracts/{id}/retention-releases", authn.RequirePermission("retention", "CREATE", subcons.CreateRelease))

	mux.Handle("GET /api/v1/ipcs", authn.RequirePermission("subcon_ipc", "READ", subcons.ListIPCs))
	mux.Handle("POST /api/v1/ipcs", authn.RequirePermission("subcon_ipc", "UPDATE", subcons.CreateIPC))
	mux.Handle("GET /api/v1/ipcs/{id}", authn.RequirePermission("subcon_ipc", "READ", subcons.GetIPC))
	mux.Handle("PUT /api/v1/ipcs/{id}", authn.RequirePermission("subcon_ipc", "UPDATE", subcons.UpdateIPC))
	mux.Handle("POST /api/v1/ipcs/{id}/submit", authn.RequirePermission("subcon_ipc", "UPDATE", subcons.SubmitIPC))
	mux.Handle("POST /api/v1/ipcs/{id}/cancel", authn.RequirePermission("subcon_ipc", "UPDATE", subcons.CancelIPC))
	mux.Handle("GET /api/v1/retention-releases/{id}", authn.RequirePermission("retention", "READ", subcons.GetRelease))
	mux.Handle("PUT /api/v1/retention-releases/{id}", authn.RequirePermission("retention", "UPDATE", subcons.UpdateRelease))
	mux.Handle("POST /api/v1/retention-releases/{id}/submit", authn.RequirePermission("retention", "UPDATE", subcons.SubmitRelease))

	mux.Handle("GET /api/v1/variation-orders", authn.Require(costs.ListVOs))
	mux.Handle("POST /api/v1/variation-orders", authn.RequirePermission("vo", "CREATE", costs.CreateVO))
	mux.Handle("GET /api/v1/variation-orders/{id}", authn.Require(costs.GetVO))
	mux.Handle("PUT /api/v1/variation-orders/{id}", authn.RequirePermission("vo", "CREATE", costs.UpdateVO))
	mux.Handle("POST /api/v1/variation-orders/{id}/submit", authn.RequirePermission("vo", "CREATE", costs.SubmitVO))
	mux.Handle("POST /api/v1/variation-orders/{id}/cancel", authn.RequirePermission("vo", "CREATE", costs.CancelVO))
	mux.Handle("POST /api/v1/variation-orders/{id}/client-decision", authn.RequirePermission("vo", "CREATE", costs.DecideVO))
	mux.Handle("POST /api/v1/variation-orders/{id}/claim", authn.RequirePermission("vo", "CREATE", costs.ClaimVO))

	mux.Handle("GET /api/v1/inspections", authn.RequirePermission("inspection", "READ", sites.ListInspections))
	mux.Handle("POST /api/v1/inspections", authn.RequirePermission("inspection", "CREATE", sites.CreateInspection))
	mux.Handle("GET /api/v1/inspections/{id}", authn.RequirePermission("inspection", "READ", sites.GetInspection))
	mux.Handle("PUT /api/v1/inspections/{id}", authn.RequirePermission("inspection", "UPDATE", sites.UpdateInspection))
	mux.Handle("POST /api/v1/inspections/{id}/submit", authn.RequirePermission("inspection", "UPDATE", sites.SubmitInspection))
	mux.Handle("POST /api/v1/inspections/{id}/close-ncr", authn.RequirePermission("inspection", "UPDATE", sites.CloseNCR))
	mux.Handle("GET /api/v1/inspections/{id}/photos/{photoId}", authn.RequirePermission("inspection", "READ", sites.GetInspectionPhoto()))
	mux.Handle("PUT /api/v1/inspections/{id}/photos/{photoId}", authn.RequirePermission("inspection", "UPDATE", sites.PutInspectionPhoto()))
	mux.Handle("DELETE /api/v1/inspections/{id}/photos/{photoId}", authn.RequirePermission("inspection", "UPDATE", sites.DeleteInspectionPhoto()))

	mux.Handle("GET /api/v1/safety-reports", authn.RequirePermission("safety", "READ", sites.ListSafety))
	mux.Handle("POST /api/v1/safety-reports", authn.RequirePermission("safety", "CREATE", sites.CreateSafety))
	mux.Handle("GET /api/v1/safety-reports/{id}", authn.RequirePermission("safety", "READ", sites.GetSafety))
	mux.Handle("POST /api/v1/safety-reports/{id}/resolve", authn.RequirePermission("safety", "UPDATE", sites.ResolveSafety))
	mux.Handle("GET /api/v1/safety-reports/{id}/photos/{photoId}", authn.RequirePermission("safety", "READ", sites.GetSafetyPhoto()))
	mux.Handle("PUT /api/v1/safety-reports/{id}/photos/{photoId}", authn.RequirePermission("safety", "UPDATE", sites.PutSafetyPhoto()))
	mux.Handle("DELETE /api/v1/safety-reports/{id}/photos/{photoId}", authn.RequirePermission("safety", "UPDATE", sites.DeleteSafetyPhoto()))

	mux.Handle("GET /api/v1/workers", authn.RequirePermission("timesheet", "CREATE", sites.ListWorkers))
	mux.Handle("GET /api/v1/timesheets", authn.RequirePermission("timesheet", "READ", sites.ListTimesheets))
	mux.Handle("POST /api/v1/timesheets", authn.RequirePermission("timesheet", "CREATE", sites.CreateTimesheet))
	mux.Handle("GET /api/v1/timesheets/{id}", authn.RequirePermission("timesheet", "READ", sites.GetTimesheet))
	mux.Handle("PUT /api/v1/timesheets/{id}", authn.RequirePermission("timesheet", "UPDATE", sites.UpdateTimesheet))
	mux.Handle("POST /api/v1/timesheets/{id}/submit", authn.RequirePermission("timesheet", "UPDATE", sites.SubmitTimesheet))
	mux.Handle("POST /api/v1/timesheets/{id}/cancel", authn.RequirePermission("timesheet", "UPDATE", sites.CancelTimesheet))

	// ผู้ยืม ผู้ส่ง และผู้รับอุปกรณ์กำหนดด้วยบทบาทตาม SOD-02 จึงตรวจใน handler
	mux.Handle("GET /api/v1/equipment-holdings", authn.RequirePermission("equipment", "READ", items.ListHoldings))
	mux.Handle("GET /api/v1/equipment-transfers", authn.RequirePermission("equipment", "READ", items.ListEquipmentTransfers))
	mux.Handle("POST /api/v1/equipment-transfers", authn.RequirePermission("equipment", "CREATE", items.CreateEquipmentTransfer))
	mux.Handle("GET /api/v1/equipment-transfers/{id}", authn.RequirePermission("equipment", "READ", items.GetEquipmentTransfer))
	mux.Handle("PUT /api/v1/equipment-transfers/{id}", authn.RequirePermission("equipment", "CREATE", items.UpdateEquipmentTransfer))
	mux.Handle("POST /api/v1/equipment-transfers/{id}/submit", authn.RequirePermission("equipment", "CREATE", items.SubmitEquipmentTransfer))
	mux.Handle("POST /api/v1/equipment-transfers/{id}/cancel", authn.RequirePermission("equipment", "CREATE", items.CancelEquipmentTransfer))
	mux.Handle("POST /api/v1/equipment-transfers/{id}/inspection", authn.RequirePermission("equipment", "CREATE", items.InspectEquipment))
	mux.Handle("POST /api/v1/equipment-transfers/{id}/ship", authn.RequirePermission("equipment", "CREATE", items.ShipEquipment))
	mux.Handle("POST /api/v1/equipment-transfers/{id}/receive", authn.RequirePermission("equipment", "CREATE", items.ReceiveEquipment))
	mux.Handle("GET /api/v1/equipment-losses", authn.RequirePermission("equipment", "READ", items.ListLosses))
	mux.Handle("POST /api/v1/equipment-losses", authn.RequirePermission("equipment", "CREATE", items.CreateLoss))
	mux.Handle("GET /api/v1/equipment-losses/{id}", authn.RequirePermission("equipment", "READ", items.GetLoss))
	mux.Handle("PUT /api/v1/equipment-losses/{id}", authn.RequirePermission("equipment", "CREATE", items.UpdateLoss))
	mux.Handle("POST /api/v1/equipment-losses/{id}/submit", authn.RequirePermission("equipment", "CREATE", items.SubmitLoss))
	mux.Handle("GET /api/v1/rental-rates", authn.RequirePermission("rental_rate", "READ", items.ListRentalRates))
	mux.Handle("POST /api/v1/rental-rates", authn.RequirePermission("rental_rate", "CREATE", items.CreateRentalRate))
	mux.Handle("GET /api/v1/rental-rates/{id}", authn.RequirePermission("rental_rate", "READ", items.GetRentalRate))
	mux.Handle("PUT /api/v1/rental-rates/{id}", authn.RequirePermission("rental_rate", "UPDATE", items.UpdateRentalRate))
	mux.Handle("POST /api/v1/rental-rates/{id}/submit", authn.RequirePermission("rental_rate", "UPDATE", items.SubmitRentalRate))

	// PM มีสิทธิ์สร้างใบโอนงบอย่างเดียวและเห็นเฉพาะใบของตนเอง (SRS 4.1) จึงตรวจสิทธิ์อ่านใน handler
	mux.Handle("GET /api/v1/budget-transfers", authn.Require(costs.ListTransfers))
	mux.Handle("POST /api/v1/budget-transfers", authn.RequirePermission("budget_transfer", "CREATE", costs.CreateTransfer))
	mux.Handle("GET /api/v1/budget-transfers/{id}", authn.Require(costs.GetTransfer))
	mux.Handle("PUT /api/v1/budget-transfers/{id}", authn.RequirePermission("budget_transfer", "CREATE", costs.UpdateTransfer))
	mux.Handle("POST /api/v1/budget-transfers/{id}/submit", authn.RequirePermission("budget_transfer", "CREATE", costs.SubmitTransfer))
	mux.Handle("POST /api/v1/budget-transfers/{id}/cancel", authn.RequirePermission("budget_transfer", "CREATE", costs.CancelTransfer))
	mux.Handle("GET /api/v1/projects/{id}/cost-position", authn.RequirePermission("eac", "CREATE", costs.GetPosition))
	mux.Handle("GET /api/v1/eac-reviews", authn.RequirePermission("eac", "READ", costs.ListEACs))
	mux.Handle("POST /api/v1/eac-reviews", authn.RequirePermission("eac", "CREATE", costs.CreateEAC))
	mux.Handle("GET /api/v1/eac-reviews/{id}", authn.RequirePermission("eac", "READ", costs.GetEAC))
	mux.Handle("PUT /api/v1/eac-reviews/{id}", authn.RequirePermission("eac", "UPDATE", costs.UpdateEAC))
	mux.Handle("POST /api/v1/eac-reviews/{id}/submit", authn.RequirePermission("eac", "UPDATE", costs.SubmitEAC))

	mux.Handle("GET /api/v1/ap-invoices", authn.RequirePermission("ap_payment", "READ", books.ListInvoices))
	mux.Handle("POST /api/v1/ap-invoices", authn.RequirePermission("ap_payment", "CREATE", books.CreateInvoice))
	mux.Handle("GET /api/v1/ap-invoices/matchable-orders", authn.RequirePermission("ap_payment", "CREATE", books.ListMatchable))
	mux.Handle("GET /api/v1/ap-invoices/{id}", authn.RequirePermission("ap_payment", "READ", books.GetInvoice))
	mux.Handle("POST /api/v1/ap-invoices/{id}/unlock", authn.RequirePermission("ap_payment", "UPDATE", books.UnlockInvoice))
	mux.Handle("POST /api/v1/ap-invoices/{id}/cancel", authn.RequirePermission("ap_payment", "UPDATE", books.CancelInvoice))
	mux.Handle("GET /api/v1/ap-payments", authn.RequirePermission("ap_payment", "READ", books.ListPayments))
	mux.Handle("POST /api/v1/ap-payments", authn.RequirePermission("ap_payment", "CREATE", books.CreatePayment))
	mux.Handle("GET /api/v1/ap-payments/{id}", authn.RequirePermission("ap_payment", "READ", books.GetPayment))
	mux.Handle("PUT /api/v1/ap-payments/{id}", authn.RequirePermission("ap_payment", "UPDATE", books.UpdatePayment))
	mux.Handle("POST /api/v1/ap-payments/{id}/submit", authn.RequirePermission("ap_payment", "UPDATE", books.SubmitPayment))
	mux.Handle("POST /api/v1/ap-payments/{id}/cancel", authn.RequirePermission("ap_payment", "UPDATE", books.CancelPayment))

	mux.Handle("GET /api/v1/ar-aging", authn.RequirePermission("ar_billing", "READ", books.GetAging))
	mux.Handle("GET /api/v1/ar-billings", authn.RequirePermission("ar_billing", "READ", books.ListBillings))
	mux.Handle("POST /api/v1/ar-billings", authn.RequirePermission("ar_billing", "CREATE", books.CreateBilling))
	mux.Handle("GET /api/v1/ar-billings/contracts", authn.RequirePermission("ar_billing", "READ", books.ListBillable))
	mux.Handle("GET /api/v1/ar-billings/{id}", authn.RequirePermission("ar_billing", "READ", books.GetBilling))
	mux.Handle("PUT /api/v1/ar-billings/{id}", authn.RequirePermission("ar_billing", "UPDATE", books.UpdateBilling))
	mux.Handle("POST /api/v1/ar-billings/{id}/submit", authn.RequirePermission("ar_billing", "UPDATE", books.SubmitBilling))
	mux.Handle("POST /api/v1/ar-billings/{id}/cancel", authn.RequirePermission("ar_billing", "UPDATE", books.CancelBilling))
	mux.Handle("POST /api/v1/ar-billings/{id}/receipts", authn.RequirePermission("ar_billing", "UPDATE", books.CreateBillingReceipt))
	mux.Handle("POST /api/v1/ar-billings/{id}/receipts/{receiptId}/void", authn.RequirePermission("ar_billing", "UPDATE", books.VoidBillingReceipt))

	// ผู้ตั้งวงเงิน ผู้ตรวจนับ และผู้ถือเงินกำหนดด้วยบทบาทและตัวบุคคล จึงตรวจเพิ่มใน handler
	mux.Handle("GET /api/v1/petty-cash/funds", authn.RequirePermission("petty_cash", "READ", books.ListFunds))
	mux.Handle("GET /api/v1/petty-cash/custodians", authn.RequirePermission("petty_cash", "APPROVE", books.ListCustodians))
	mux.Handle("PUT /api/v1/projects/{id}/petty-cash-fund", authn.RequirePermission("petty_cash", "APPROVE", books.SaveFund))
	mux.Handle("POST /api/v1/petty-cash/funds/{id}/counts", authn.RequirePermission("petty_cash", "READ", books.CountFund))
	mux.Handle("GET /api/v1/petty-cash/vouchers", authn.RequirePermission("petty_cash", "READ", books.ListVouchers))
	mux.Handle("POST /api/v1/petty-cash/vouchers", authn.RequirePermission("petty_cash", "CREATE", books.CreateVoucher))
	mux.Handle("GET /api/v1/petty-cash/vouchers/{id}", authn.RequirePermission("petty_cash", "READ", books.GetVoucher))
	mux.Handle("PUT /api/v1/petty-cash/vouchers/{id}", authn.RequirePermission("petty_cash", "UPDATE", books.UpdateVoucher))
	mux.Handle("POST /api/v1/petty-cash/vouchers/{id}/submit", authn.RequirePermission("petty_cash", "UPDATE", books.SubmitVoucher))
	mux.Handle("POST /api/v1/petty-cash/vouchers/{id}/cancel", authn.RequirePermission("petty_cash", "UPDATE", books.CancelVoucher))
	mux.Handle("GET /api/v1/petty-cash/vouchers/{id}/photos/{photoId}", authn.RequirePermission("petty_cash", "READ", books.GetVoucherPhoto))
	mux.Handle("PUT /api/v1/petty-cash/vouchers/{id}/photos/{photoId}", authn.RequirePermission("petty_cash", "UPDATE", books.PutVoucherPhoto))
	mux.Handle("DELETE /api/v1/petty-cash/vouchers/{id}/photos/{photoId}", authn.RequirePermission("petty_cash", "UPDATE", books.DeleteVoucherPhoto))

	mux.Handle("GET /api/v1/accounting-periods", authn.RequirePermission("closing", "READ", books.ListPeriods))
	mux.Handle("GET /api/v1/accounting-periods/{period}", authn.RequirePermission("closing", "READ", books.GetPeriod))
	mux.Handle("POST /api/v1/accounting-periods/{period}/recognize", authn.RequirePermission("closing", "CREATE", books.Recognize))
	mux.Handle("POST /api/v1/accounting-periods/{period}/close", authn.RequirePermission("closing", "UPDATE", books.ClosePeriod))
	mux.Handle("POST /api/v1/accounting-periods/{period}/reopen", authn.RequirePermission("closing", "READ", books.RequestReopen))
	mux.Handle("GET /api/v1/period-reopens/{id}", authn.RequirePermission("closing", "READ", books.GetReopen))
	mux.Handle("GET /api/v1/onerous-provisions/{id}", authn.RequirePermission("closing", "READ", books.GetProvision))

	mux.Handle("GET /api/v1/opening-balances", authn.RequirePermission("opening_balance", "READ", books.ListOpenings))
	mux.Handle("POST /api/v1/opening-balances", authn.RequirePermission("opening_balance", "CREATE", books.CreateOpening))
	mux.Handle("GET /api/v1/opening-balances/template", authn.RequirePermission("opening_balance", "CREATE", books.OpeningTemplate))
	mux.Handle("POST /api/v1/opening-balances/parse", authn.RequirePermission("opening_balance", "CREATE", books.ParseOpening))
	mux.Handle("GET /api/v1/opening-balances/{id}", authn.RequirePermission("opening_balance", "READ", books.GetOpening))
	mux.Handle("PUT /api/v1/opening-balances/{id}", authn.RequirePermission("opening_balance", "UPDATE", books.UpdateOpening))
	mux.Handle("POST /api/v1/opening-balances/{id}/submit", authn.RequirePermission("opening_balance", "UPDATE", books.SubmitOpening))
	mux.Handle("POST /api/v1/opening-balances/{id}/cancel", authn.RequirePermission("opening_balance", "UPDATE", books.CancelOpening))

	// ผู้ส่งออกและผู้ดาวน์โหลดไฟล์ธนาคารกำหนดด้วยบทบาทและ SOD-09 จึงตรวจเพิ่มใน handler
	mux.Handle("GET /api/v1/bank-exports", authn.RequirePermission("ap_payment", "READ", books.ListExports))
	mux.Handle("POST /api/v1/bank-exports", authn.RequirePermission("ap_payment", "UPDATE", books.CreateExport))
	mux.Handle("GET /api/v1/bank-exports/{id}", authn.RequirePermission("ap_payment", "READ", books.GetExport))
	mux.Handle("GET /api/v1/bank-exports/{id}/file", authn.RequirePermission("ap_payment", "UPDATE", books.DownloadExport))
	mux.Handle("POST /api/v1/bank-exports/{id}/confirm-paid", authn.RequirePermission("ap_payment", "UPDATE", books.ConfirmPaid))
	mux.Handle("POST /api/v1/ar-billings/{id}/etax", authn.RequirePermission("ar_billing", "UPDATE", books.SendETax))
	mux.Handle("GET /api/v1/ar-billings/{id}/etax/{kind}", authn.RequirePermission("ar_billing", "READ", books.GetETaxFile))

	mux.Handle("GET /api/v1/gl/batches", authn.RequirePermission("gl", "READ", ledger.ListBatches))
	mux.Handle("POST /api/v1/gl/batches", authn.RequirePermission("gl", "CREATE", ledger.CreateBatch))
	mux.Handle("GET /api/v1/gl/batches/{id}", authn.RequirePermission("gl", "READ", ledger.GetBatch))
	mux.Handle("GET /api/v1/gl/batches/{id}/file", authn.RequirePermission("gl", "READ", ledger.DownloadBatch))
	mux.Handle("POST /api/v1/gl/batches/{id}/send", authn.RequirePermission("gl", "CREATE", ledger.ResendBatch))
	mux.Handle("POST /api/v1/gl/batches/{id}/confirm", authn.RequirePermission("gl", "UPDATE", ledger.ConfirmBatch))
	mux.Handle("GET /api/v1/gl/vouchers/{id}", authn.RequirePermission("gl", "READ", ledger.GetVoucher))
	mux.Handle("GET /api/v1/gl/accounts", authn.RequirePermission("gl", "READ", ledger.ListMappings))
	mux.Handle("PUT /api/v1/gl/accounts", authn.RequirePermission("gl", "UPDATE", ledger.SaveMappings))

	// ระบบ HR ไม่มี session ใช้ลายเซ็น HMAC แทน
	mux.Handle("POST /api/v1/integrations/hr/events", httpx.HandlerFunc(feeds.Webhook))
	mux.Handle("GET /api/v1/integrations", authn.RequirePermission("integration", "READ", feeds.Get))

	mux.Handle("GET /api/v1/reports", authn.RequirePermission("report", "READ", reports.List))
	mux.Handle("GET /api/v1/reports/{code}", authn.RequirePermission("report", "READ", reports.Get))
	mux.Handle("GET /api/v1/reports/{code}/file", authn.RequirePermission("report", "READ", reports.Download))
	mux.Handle("GET /api/v1/control-exceptions", authn.RequirePermission("control_exception", "READ", watch.ListExceptions))
	mux.Handle("POST /api/v1/control-exceptions/{id}/review", authn.RequirePermission("control_exception", "UPDATE", watch.ReviewException))
	mux.Handle("GET /api/v1/audit-log", authn.RequirePermission("audit_log", "READ", watch.ListAuditLog))
	mux.Handle("GET /api/v1/audit-log/status", authn.RequirePermission("audit_log", "READ", watch.GetAuditStatus))
	mux.Handle("POST /api/v1/audit-log/verify", authn.RequirePermission("audit_log", "READ", watch.VerifyAuditLog))
	mux.Handle("GET /api/v1/sod-counts", authn.RequirePermission("sod", "READ", watch.SoDCounts))
	mux.Handle("GET /api/v1/access-reviews", authn.RequirePermission("access_review", "READ", watch.ListReviews))
	mux.Handle("POST /api/v1/access-reviews/{id}/decide", authn.RequirePermission("access_review", "UPDATE", watch.Decide))

	mux.Handle("GET /api/v1/settings/parameters", authn.RequirePermission("settings", "READ", admin.ListParameters))
	mux.Handle("GET /api/v1/settings/parameter-changes", authn.RequirePermission("settings", "READ", admin.ListParameterChanges))
	mux.Handle("POST /api/v1/settings/parameter-changes", authn.RequirePermission("settings", "UPDATE", admin.ProposeParameter))
	mux.Handle("GET /api/v1/settings/parameter-changes/{id}", authn.RequirePermission("settings", "READ", admin.GetParameterChange))
	mux.Handle("GET /api/v1/settings/toa-versions", authn.RequirePermission("settings", "READ", admin.ListToaVersions))
	mux.Handle("POST /api/v1/settings/toa-versions", authn.RequirePermission("settings", "CREATE", admin.CreateToaVersion))
	mux.Handle("GET /api/v1/settings/toa-versions/{id}", authn.RequirePermission("settings", "READ", admin.GetToaVersion))
	mux.Handle("PUT /api/v1/settings/toa-versions/{id}", authn.RequirePermission("settings", "UPDATE", admin.UpdateToaVersion))
	mux.Handle("POST /api/v1/settings/toa-versions/{id}/submit", authn.RequirePermission("settings", "UPDATE", admin.SubmitToaVersion))
	mux.Handle("POST /api/v1/settings/toa-versions/{id}/cancel", authn.RequirePermission("settings", "UPDATE", admin.CancelToaVersion))
	mux.Handle("GET /api/v1/settings/roles", authn.RequirePermission("settings", "READ", admin.ListRoles))
	mux.Handle("GET /api/v1/settings/users", authn.RequirePermission("settings", "READ", admin.ListUsers))
	mux.Handle("POST /api/v1/settings/users", authn.RequirePermission("settings", "CREATE", admin.CreateUser))
	mux.Handle("GET /api/v1/settings/users/{id}", authn.RequirePermission("settings", "READ", admin.GetUser))
	mux.Handle("PUT /api/v1/settings/users/{id}", authn.RequirePermission("settings", "UPDATE", admin.UpdateUser))
	mux.Handle("PUT /api/v1/settings/users/{id}/roles", authn.RequirePermission("settings", "UPDATE", admin.SetUserRoles))
	mux.Handle("PUT /api/v1/settings/users/{id}/status", authn.RequirePermission("settings", "UPDATE", admin.SetUserStatus))
	mux.Handle("GET /api/v1/settings/approvers", authn.RequirePermission("settings", "READ", admin.ListApprovers))
	mux.Handle("PUT /api/v1/settings/approvers/{role}", authn.RequirePermission("settings", "UPDATE", admin.SetApprovers))
	mux.Handle("GET /api/v1/delegations", authn.RequirePermission("delegation", "READ", admin.ListDelegations))
	mux.Handle("GET /api/v1/delegations/options", authn.RequirePermission("delegation", "CREATE", admin.DelegationOptions))
	mux.Handle("POST /api/v1/delegations", authn.RequirePermission("delegation", "CREATE", admin.CreateDelegation))
	mux.Handle("POST /api/v1/delegations/{id}/revoke", authn.RequirePermission("delegation", "READ", admin.RevokeDelegation))
	mux.Handle("GET /api/v1/notifications", authn.Require(admin.ListNotifications))
	mux.Handle("POST /api/v1/notifications/read", authn.Require(admin.ReadNotifications))

	// กัน CSRF ด้วย Sec-Fetch-Site / Origin คู่กับ cookie แบบ SameSite=Lax
	return httpx.Middleware(http.NewCrossOriginProtection().Handler(mux)), nil
}
