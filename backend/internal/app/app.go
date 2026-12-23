// Package app ประกอบโมดูลทั้งหมดเป็น HTTP handler เดียว
package app

import (
	"context"
	"net/http"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/cost"
	"ecms/backend/internal/inventory"
	"ecms/backend/internal/platform/config"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/procurement"
	"ecms/backend/internal/project"
)

func New(ctx context.Context, cfg config.Config, d *db.DB) (http.Handler, error) {
	authn := auth.NewService(d, cfg.Env != config.Development)
	approvals := approval.NewService(d)
	projects := project.NewService(d)
	costs := cost.NewService(d)
	items := inventory.NewService(d)
	purchasing := procurement.NewService(d, approvals)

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
	mux.Handle("POST /api/v1/auth/logout", authn.Require(authn.Logout))
	mux.Handle("GET /api/v1/me", authn.Require(authn.Me))

	mux.Handle("GET /api/v1/projects", authn.Require(projects.List))
	mux.Handle("GET /api/v1/projects/{id}/wbs", authn.Require(projects.ListWBS))
	mux.Handle("GET /api/v1/projects/{id}/budgets", authn.Require(costs.ListBudgets))
	mux.Handle("GET /api/v1/items", authn.RequirePermission("item", "READ", items.ListItems))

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
