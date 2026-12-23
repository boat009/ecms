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
	purchasing := procurement.NewService(d, approvals, cfg.DataKeys)
	files, err := blob.Open(cfg.Storage)
	if err != nil {
		return nil, err
	}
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

	// กัน CSRF ด้วย Sec-Fetch-Site / Origin คู่กับ cookie แบบ SameSite=Lax
	return httpx.Middleware(http.NewCrossOriginProtection().Handler(mux)), nil
}
