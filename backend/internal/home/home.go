// Package home รวมข้อมูลของหน้าแรกและหน้าเอกสารของฉันจากทุกโมดูล อ่านอย่างเดียว
package home

import (
	"context"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
)

type Service struct{ db *db.DB }

func NewService(d *db.DB) *Service { return &Service{db: d} }

// Card คือตัวเลขหนึ่งช่องบนหน้าแรก หน้าเว็บเป็นผู้กำหนดชื่อ หน่วย และลิงก์จาก Code
type Card struct {
	Code  string           `json:"code"`
	Value *decimal.Decimal `json:"value"` // ว่างเมื่อยังไม่มีข้อมูลให้คำนวณ
}

type source struct {
	resource string // ต้องอ่านทะเบียนต้นทางได้ จึงจะเห็นตัวเลขสรุป
	money    bool
	sql      string
}

// sources อ่านในขอบเขตโครงการของผู้ใช้ ตารางใบโอนไม่มี Row-Level Security จึงกรองผ่านคลังที่ผู้ใช้เห็น
var sources = map[string]source{
	"PROJECTS_ACTIVE": {"site_pr", false, `SELECT count(*) FROM project.projects WHERE status = 'ACTIVE'`},
	"BUDGET_NEAR_LIMIT": {"boq", true, `SELECT count(*) FROM (SELECT b.project_id FROM cost.project_budgets b JOIN project.projects p ON p.id = b.project_id AND p.status IN ('ACTIVE','ON_HOLD')
		GROUP BY 1 HAVING sum(b.control_budget) > 0 AND sum(b.committed + b.uninstalled + b.actual) >= 0.9 * sum(b.control_budget)) x`},
	"LOSS_PROJECTS":    {"closing", true, `SELECT count(*) FROM (` + latest + `) r WHERE r.eac_amount > r.contract_value`},
	"MARGIN_PCT":       {"closing", true, `SELECT round(100 * (sum(r.contract_value) - sum(r.eac_amount)) / nullif(sum(r.contract_value), 0), 2) FROM (` + latest + `) r`},
	"REVENUE":          {"closing", true, `SELECT sum(r.cumulative_revenue) FROM (` + latest + `) r`},
	"EAC_DUE":          {"eac", false, `SELECT count(*) FROM project.projects p WHERE p.status = 'ACTIVE' AND NOT EXISTS (SELECT 1 FROM cost.eac_reviews e WHERE e.project_id = p.id AND e.status = 'APPROVED' AND e.period = ` + thisMonth + `)`},
	"BOQ_OPEN":         {"boq", false, `SELECT count(*) FROM cost.boqs WHERE status IN ('DRAFT','PENDING_APPROVAL','RETURNED')`},
	"VO_WITH_CLIENT":   {"vo", false, `SELECT count(*) FROM cost.variation_orders WHERE status IN ('SUBMITTED_TO_CLIENT','UNAPPROVED_CLAIM')`},
	"IPC_PENDING":      {"subcon_ipc", false, `SELECT count(*) FROM subcon.ipcs WHERE status = 'PENDING_APPROVAL'`},
	"PR_TO_ORDER":      {"po", false, `SELECT count(*) FROM procurement.purchase_requisitions WHERE status = 'APPROVED'`},
	"PO_LATE":          {"po", false, `SELECT count(*) FROM procurement.purchase_orders WHERE status IN ('APPROVED','PARTIALLY_RECEIVED') AND delivery_date < ` + today},
	"VENDOR_REQUESTS":  {"vendor", false, `SELECT count(*) FROM procurement.vendors WHERE status = 'REQUESTED'`},
	"GR_EXCEPTIONS":    {"gr", false, `SELECT count(*) FROM procurement.goods_receipts WHERE status = 'EXCEPTION'`},
	"LOW_STOCK":        {"stock", false, `SELECT count(*) FROM inventory.stock_balances b JOIN inventory.warehouses w ON w.id = b.warehouse_id AND w.kind = 'HQ' WHERE b.on_hand - b.reserved < b.reorder_point`},
	"MR_TO_SHIP":       {"stock", false, `SELECT count(*) FROM inventory.material_requisitions WHERE status = 'APPROVED_RESERVED'`},
	"IN_TRANSIT":       {"stock", false, `SELECT count(*) FROM inventory.stock_transfer_orders t JOIN inventory.warehouses w ON w.id = t.to_warehouse WHERE t.status = 'IN_TRANSIT'`},
	"INSPECTIONS_OPEN": {"inspection", false, `SELECT count(*) FROM site.inspection_requests WHERE status = 'PENDING_APPROVAL'`},
	"NCR_OPEN":         {"inspection", false, `SELECT count(*) FROM site.inspection_requests WHERE status = 'NCR_OPEN'`},
	"DAILY_REPORTS":    {"timeline", false, `SELECT count(*) FROM project.daily_reports WHERE status = 'PENDING_L1_APPROVAL'`},
	"TIMESHEETS":       {"timesheet", false, `SELECT count(*) FROM site.timesheets WHERE status IN ('DRAFT','PENDING_L1_APPROVAL','RETURNED')`},
	"SAFETY_OPEN":      {"safety", false, `SELECT count(*) FROM site.safety_reports WHERE status = 'OPEN'`},
	"PETTY_CASH":       {"petty_cash", false, `SELECT count(*) FROM finance.petty_cash_vouchers WHERE status IN ('DRAFT','PENDING_APPROVAL','RETURNED')`},
	"AP_ON_HOLD":       {"ap_payment", false, `SELECT count(*) FROM finance.ap_invoices WHERE match_status = 'ON_HOLD_MATCH'`},
	"PAYMENTS_TO_SEND": {"gl", false, `SELECT count(*) FROM finance.ap_payments WHERE status = 'APPROVED'`},
	"AR_OVERDUE": {"ar_billing", true, `SELECT coalesce(sum(greatest(b.gross_amount - b.advance_deduct - b.retention_deduct + b.vat_amount -
		coalesce((SELECT sum(r.amount + r.wht_amount) FROM finance.ar_receipts r WHERE r.billing_id = b.id AND r.voided_at IS NULL), 0), 0)), 0)
		FROM finance.ar_billings b WHERE b.status IN ('APPROVED','ETAX_ISSUED','ETAX_FAILED','PARTIALLY_PAID') AND b.due_date < ` + today},
	"EXCEPTIONS_OPEN":    {"control_exception", false, `SELECT count(*) FROM core.control_exceptions WHERE reviewed_at IS NULL`},
	"DENIED_WEEK":        {"audit_log", false, `SELECT count(*) FROM core.audit_log WHERE action = 'DENIED' AND occurred_at > now() - interval '7 days'`},
	"ACCESS_TO_REVIEW":   {"access_review", false, `SELECT count(*) FROM iam.access_reviews WHERE decision IS NULL`},
	"USERS_ACTIVE":       {"settings", false, `SELECT count(*) FROM iam.users WHERE status = 'ACTIVE' AND NOT is_system`},
	"SETTINGS_PENDING":   {"settings", false, `SELECT (SELECT count(*) FROM core.parameter_changes WHERE status = 'PENDING_APPROVAL') + (SELECT count(*) FROM core.toa_versions WHERE status = 'PENDING_APPROVAL')`},
	"INTEGRATION_FAILED": {"integration", false, `SELECT (SELECT count(*) FROM integration.gl_batches WHERE status = 'FAILED') + (SELECT count(*) FROM finance.ar_billings WHERE status = 'ETAX_FAILED') + (SELECT count(*) FROM core.jobs WHERE status = 'DEAD')`},
}

const (
	today     = `(now() AT TIME ZONE 'Asia/Bangkok')::date`
	thisMonth = `date_trunc('month', now() AT TIME ZONE 'Asia/Bangkok')::date`
	latest    = `SELECT DISTINCT ON (project_id) * FROM finance.revenue_recognitions ORDER BY project_id, period DESC`
)

// cardsByRole คือสี่ตัวเลขที่บทบาทนั้นต้องลงมือทำหรือติดตามก่อน ผู้ถือหลายบทบาทเห็นรวมกันไม่เกินแปดช่อง
var cardsByRole = map[string][]string{
	"MD":                   {"PROJECTS_ACTIVE", "REVENUE", "MARGIN_PCT", "LOSS_PROJECTS"},
	"CFO":                  {"REVENUE", "MARGIN_PCT", "AR_OVERDUE", "AP_ON_HOLD"},
	"SENIOR_PM":            {"PROJECTS_ACTIVE", "BUDGET_NEAR_LIMIT", "VO_WITH_CLIENT", "PO_LATE"},
	"PM":                   {"DAILY_REPORTS", "BUDGET_NEAR_LIMIT", "PO_LATE", "NCR_OPEN"},
	"QS_MANAGER":           {"BOQ_OPEN", "VO_WITH_CLIENT", "IPC_PENDING", "BUDGET_NEAR_LIMIT"},
	"SENIOR_QS":            {"BOQ_OPEN", "VO_WITH_CLIENT", "IPC_PENDING", "PROJECTS_ACTIVE"},
	"COST_CONTROL_MANAGER": {"BUDGET_NEAR_LIMIT", "EAC_DUE", "LOSS_PROJECTS", "EXCEPTIONS_OPEN"},
	"SENIOR_COST_ENGINEER": {"EAC_DUE", "BUDGET_NEAR_LIMIT", "LOSS_PROJECTS", "MARGIN_PCT"},
	"PROCUREMENT_MANAGER":  {"PR_TO_ORDER", "PO_LATE", "VENDOR_REQUESTS", "GR_EXCEPTIONS"},
	"SENIOR_BUYER":         {"PR_TO_ORDER", "PO_LATE", "GR_EXCEPTIONS", "LOW_STOCK"},
	"PROCUREMENT_ADMIN":    {"VENDOR_REQUESTS", "PR_TO_ORDER", "PO_LATE"},
	"WAREHOUSE_MANAGER":    {"LOW_STOCK", "MR_TO_SHIP", "IN_TRANSIT", "GR_EXCEPTIONS"},
	"WAREHOUSE_OFFICER":    {"MR_TO_SHIP", "IN_TRANSIT", "LOW_STOCK", "GR_EXCEPTIONS"},
	"ACCOUNTING_MANAGER":   {"AP_ON_HOLD", "PAYMENTS_TO_SEND", "AR_OVERDUE", "PETTY_CASH"},
	"SENIOR_ACCOUNTANT":    {"AP_ON_HOLD", "PAYMENTS_TO_SEND", "AR_OVERDUE", "PETTY_CASH"},
	"INTERNAL_AUDIT":       {"EXCEPTIONS_OPEN", "DENIED_WEEK", "ACCESS_TO_REVIEW", "AP_ON_HOLD"},
	"SYSTEM_ADMIN":         {"USERS_ACTIVE", "ACCESS_TO_REVIEW", "INTEGRATION_FAILED", "DENIED_WEEK"},
	"SITE_ENGINEER":        {"DAILY_REPORTS", "NCR_OPEN", "TIMESHEETS", "IN_TRANSIT"},
	"FOREMAN":              {"DAILY_REPORTS", "TIMESHEETS", "SAFETY_OPEN", "NCR_OPEN"},
	"SITE_ADMIN":           {"PETTY_CASH", "DAILY_REPORTS", "SAFETY_OPEN"},
	"SITE_STORE":           {"MR_TO_SHIP", "IN_TRANSIT", "GR_EXCEPTIONS"},
	"QC_ENGINEER":          {"INSPECTIONS_OPEN", "NCR_OPEN", "GR_EXCEPTIONS"},
	"SAFETY_OFFICER":       {"SAFETY_OPEN"},
}

const maxCards = 8

func cardsFor(u *auth.User) []string {
	var out []string
	for _, r := range u.Roles {
		for _, code := range cardsByRole[r.Code] {
			s := sources[code]
			if !slices.Contains(out, code) && u.Can(s.resource, "READ") && !(s.money && u.HidesCost) {
				out = append(out, code)
			}
		}
	}
	return out[:min(len(out), maxCards)]
}

// ProjectRow เรียงจากวันส่งมอบที่ใกล้ที่สุด UsedPct ว่างเมื่อผู้ใช้ไม่มีสิทธิ์เห็นงบ
type ProjectRow struct {
	ID           uuid.UUID        `json:"id"`
	Code         string           `json:"code"`
	Name         string           `json:"name"`
	Status       string           `json:"status"`
	PM           *string          `json:"pm"`
	DeliveryDate *string          `json:"deliveryDate"`
	UsedPct      *decimal.Decimal `json:"usedPct"`
	Remaining    *decimal.Decimal `json:"remaining"`
}

func (s *Service) Home(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	out := struct {
		Cards    []Card       `json:"cards"`
		Projects []ProjectRow `json:"projects"`
	}{Cards: []Card{}, Projects: []ProjectRow{}}
	if err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		for _, code := range cardsFor(u) {
			c := Card{Code: code}
			if err := tx.QueryRow(ctx, sources[code].sql).Scan(&c.Value); err != nil {
				return err
			}
			out.Cards = append(out.Cards, c)
		}
		if !u.Can("site_pr", "READ") {
			return nil
		}
		out.Projects, err = db.List[ProjectRow](ctx, tx, `
			SELECT p.id, p.code, p.name, p.status, m.display_name, coalesce(c.delivery_date, p.end_date)::text,
			  CASE WHEN $1 AND b.control > 0 THEN round(100 * b.used / b.control, 1) END, CASE WHEN $1 THEN b.control - b.used END
			FROM project.projects p LEFT JOIN iam.users m ON m.id = p.pm_id
			LEFT JOIN project.client_contracts c ON c.project_id = p.id AND c.status = 'APPROVED_LOCKED'
			LEFT JOIN LATERAL (SELECT sum(control_budget) AS control, sum(committed + uninstalled + actual) AS used FROM cost.project_budgets WHERE project_id = p.id) b ON true
			WHERE p.status IN ('ACTIVE','ON_HOLD') ORDER BY 6 NULLS LAST, p.code LIMIT 10`, !u.HidesCost && u.Can("boq", "READ"))
		return err
	}); err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// MyDocument คือเอกสารที่ผู้ใช้สร้างเอง Stage บอกว่างานอยู่ที่ใคร: TODO ที่ผู้สร้าง, WAITING ที่คนอื่น, DONE จบแล้ว
type MyDocument struct {
	Type      string     `json:"type"`
	ID        uuid.UUID  `json:"id"`
	DocNo     string     `json:"docNo"`
	Title     string     `json:"title"`
	Project   *string    `json:"project"`
	Status    string     `json:"status"`
	Stage     string     `json:"stage"`
	CreatedAt time.Time  `json:"createdAt"`
	WaitingOn []string   `json:"waitingOn"`
	Since     *time.Time `json:"since"`
	Note      *string    `json:"note"` // เหตุผลที่ถูกส่งกลับครั้งล่าสุด
}

const maxDocuments = 300

// MyDocuments อ่านด้วย SystemScope เพราะใบโอนที่ปลายทางอยู่นอกขอบเขตก็ยังเป็นเอกสารของผู้สร้าง เงื่อนไข created_by เป็นตัวจำกัดสิทธิ์
func (s *Service) MyDocuments(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var out []MyDocument
	if err := s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) (err error) {
		out, err = myDocuments(ctx, tx, u.ID)
		return err
	}); err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

func myDocuments(ctx context.Context, tx pgx.Tx, user uuid.UUID) ([]MyDocument, error) {
	return db.List[MyDocument](ctx, tx, `
		SELECT d.doc_type, d.id, d.doc_no, d.title, p.code, d.status, s.stage, d.created_at, coalesce(q.names, '{}'), q.since, n.comment
		FROM core.documents d LEFT JOIN project.projects p ON p.id = d.project_id
		CROSS JOIN LATERAL (SELECT CASE
		  WHEN d.status IN ('DRAFT','RETURNED','COUNTING','ETAX_FAILED') THEN 'TODO'
		  WHEN d.status LIKE 'PENDING%' OR d.status IN ('REQUESTED','SUBMITTED','SUBMITTED_TO_CLIENT','UNAPPROVED_CLAIM','NCR_OPEN','OPEN','EXCEPTION','IN_TRANSIT','DISCREPANCY_ON_HOLD','ON_HOLD_MATCH','ON_HOLD_BANK') THEN 'WAITING'
		  ELSE 'DONE' END AS stage) s
		LEFT JOIN LATERAL (
		  SELECT array_agg(DISTINCT a.display_name) AS names, min(l.activated_at) AS since
		  FROM core.approval_requests r JOIN core.approval_slots l ON l.request_id = r.id AND l.step_no = r.current_step AND l.status = 'WAITING' JOIN iam.users a ON a.id = l.assigned_to
		  WHERE r.doc_id = d.id AND r.status = 'PENDING') q ON s.stage = 'WAITING'
		LEFT JOIN LATERAL (
		  SELECT l.comment FROM core.approval_requests r JOIN core.approval_slots l ON l.request_id = r.id AND l.status = 'RETURNED'
		  WHERE r.doc_id = d.id ORDER BY l.decided_at DESC LIMIT 1) n ON d.status = 'RETURNED'
		WHERE d.created_by = $1
		ORDER BY array_position(ARRAY['TODO','WAITING','DONE'], s.stage), d.created_at DESC, d.id LIMIT $2`, user, maxDocuments)
}
