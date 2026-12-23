package cost

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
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

const (
	docBOQ      = "BOQ"
	maxBOQLines = 5000
	maxBOQBody  = 8 << 20
)

type BOQSummary struct {
	ID           uuid.UUID       `json:"id"`
	DocNo        string          `json:"docNo"`
	ProjectID    uuid.UUID       `json:"projectId"`
	ProjectCode  string          `json:"projectCode"`
	ProjectName  string          `json:"projectName"`
	LineCount    int             `json:"lineCount"`
	SellingTotal decimal.Decimal `json:"sellingTotal"`
	ControlTotal decimal.Decimal `json:"controlTotal"`
	Status       string          `json:"status"`
	CreatedBy    string          `json:"createdBy"`
	CreatedAt    time.Time       `json:"createdAt"`
}

type BOQLine struct {
	WBSCode       string          `json:"wbsCode"`
	ItemCode      string          `json:"itemCode"`
	Description   string          `json:"description"`
	Unit          string          `json:"unit"`
	Qty           decimal.Decimal `json:"qty"`
	SellingAmount decimal.Decimal `json:"sellingAmount"`
	ControlAmount decimal.Decimal `json:"controlAmount"`
}

type BOQWBSTotal struct {
	WBSCode string          `json:"wbsCode"`
	WBSName string          `json:"wbsName"`
	Selling decimal.Decimal `json:"sellingAmount"`
	Control decimal.Decimal `json:"controlAmount"`
}

type BOQ struct {
	BOQSummary
	OverPriceReason *string             `json:"overPriceReason"`
	Version         int                 `json:"version"`
	CanEdit         bool                `json:"canEdit"`
	WBSTotals       []BOQWBSTotal       `json:"wbsTotals"`
	Lines           []BOQLine           `json:"lines"`
	Route           *approval.RouteView `json:"route"`
}

const boqSQL = `
	SELECT q.id, 'BOQ-' || p.code || '-R' || q.revision, p.id, p.code, p.name, l.n::int, l.selling, l.control, q.status, u.display_name, q.created_at
	FROM cost.boqs q JOIN project.projects p ON p.id = q.project_id JOIN iam.users u ON u.id = q.created_by
	CROSS JOIN LATERAL (SELECT count(*) AS n, coalesce(sum(selling_amount), 0) AS selling, coalesce(sum(control_amount), 0) AS control FROM cost.boq_lines WHERE boq_id = q.id) l`

func requireCost(u *auth.User) error {
	if u.HidesCost || !u.Can("boq", "READ") {
		return httpx.ErrForbidden
	}
	return nil
}

func (s *Service) ListBOQs(w http.ResponseWriter, r *http.Request) error {
	u := auth.Current(r.Context())
	if err := requireCost(u); err != nil {
		return err
	}
	var out []BOQSummary
	err := s.db.InTx(r.Context(), u.Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[BOQSummary](r.Context(), tx, boqSQL+` ORDER BY p.code, q.revision DESC`)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

func (s *Service) GetBOQ(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondBOQ(w, r, http.StatusOK, id)
}

func (s *Service) respondBOQ(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	if err := requireCost(u); err != nil {
		return err
	}
	q := &BOQ{}
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		found, err := db.List[BOQSummary](ctx, tx, boqSQL+` WHERE q.id = $1`, id)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return httpx.ErrNotFound
		}
		q.BOQSummary = found[0]
		var creator uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT over_price_reason, version, created_by FROM cost.boqs WHERE id = $1`, id).Scan(&q.OverPriceReason, &q.Version, &creator); err != nil {
			return err
		}
		q.CanEdit = creator == u.ID && boqEditable(q.Status)
		if q.WBSTotals, err = db.List[BOQWBSTotal](ctx, tx, `
			SELECT w.code, w.name_th, sum(l.selling_amount), sum(l.control_amount) FROM cost.boq_lines l JOIN project.wbs_codes w ON w.id = l.wbs_id
			WHERE l.boq_id = $1 GROUP BY w.id ORDER BY w.code`, id); err != nil {
			return err
		}
		if q.Lines, err = db.List[BOQLine](ctx, tx, `
			SELECT w.code, coalesce(i.code, ''), l.description, l.unit, l.qty, l.selling_amount, l.control_amount
			FROM cost.boq_lines l JOIN project.wbs_codes w ON w.id = l.wbs_id LEFT JOIN inventory.items i ON i.id = l.item_id WHERE l.boq_id = $1 ORDER BY l.line_no`, id); err != nil {
			return err
		}
		q.Route, err = approval.LatestRoute(ctx, tx, docBOQ, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, status, q)
}

func boqEditable(status string) bool { return status == "DRAFT" || status == "RETURNED" }

type BOQInput struct {
	ProjectID       uuid.UUID `json:"projectId"`
	OverPriceReason string    `json:"overPriceReason"`
	Lines           []BOQLine `json:"lines"`
	Version         int       `json:"version"`
}

// catalog คือรหัสที่ใช้ใน BOQ ได้
type catalog struct {
	wbs   map[string]uuid.UUID
	items map[string]catalogItem
}

type catalogItem struct {
	id   uuid.UUID
	unit string
}

func loadCatalog(ctx context.Context, tx pgx.Tx) (catalog, error) {
	c := catalog{wbs: map[string]uuid.UUID{}, items: map[string]catalogItem{}}
	var id uuid.UUID
	var code, unit string
	rows, err := tx.Query(ctx, `SELECT id, code FROM project.wbs_codes WHERE is_active`)
	if err != nil {
		return c, err
	}
	if _, err := pgx.ForEachRow(rows, []any{&id, &code}, func() error { c.wbs[code] = id; return nil }); err != nil {
		return c, err
	}
	rows, err = tx.Query(ctx, `SELECT id, code, unit FROM inventory.items WHERE status = 'ACTIVE'`)
	if err != nil {
		return c, err
	}
	_, err = pgx.ForEachRow(rows, []any{&id, &code, &unit}, func() error { c.items[code] = catalogItem{id, unit}; return nil })
	return c, err
}

// check ตรวจหนึ่งบรรทัด key คือชื่อช่อง ใช้ทั้งตอนอ่านไฟล์และตอนบันทึก
func (l *BOQLine) check(c catalog, add func(field, message string)) {
	l.WBSCode, l.ItemCode = strings.ToUpper(strings.TrimSpace(l.WBSCode)), strings.ToUpper(strings.TrimSpace(l.ItemCode))
	l.Description, l.Unit = strings.TrimSpace(l.Description), strings.TrimSpace(l.Unit)
	if l.WBSCode == "" {
		add("wbsCode", "ไม่มีรหัส WBS")
	} else if _, ok := c.wbs[l.WBSCode]; !ok {
		add("wbsCode", "ไม่พบรหัส WBS "+l.WBSCode+" ในระบบ")
	}
	if l.ItemCode != "" {
		if item, ok := c.items[l.ItemCode]; !ok {
			add("itemCode", "ไม่พบรหัสสินค้า "+l.ItemCode+" หรือยังไม่เปิดใช้งาน")
		} else if l.Unit != item.unit {
			add("unit", "หน่วยต้องตรงกับทะเบียนสินค้า ("+item.unit+")")
		}
	}
	if l.Description == "" || len(l.Description) > 3000 {
		add("description", "โปรดระบุรายการ ไม่เกิน 1,000 ตัวอักษร")
	}
	if l.Unit == "" || len(l.Unit) > 150 {
		add("unit", "โปรดระบุหน่วย")
	}
	if !valid.Decimal(l.Qty, 4) || l.Qty.Sign() == 0 {
		add("qty", "ปริมาณต้องมากกว่า 0 และมีทศนิยมไม่เกิน 4 ตำแหน่ง")
	}
	if !valid.Decimal(l.SellingAmount, 2) {
		add("sellingAmount", "ราคาเสนอขายต้องไม่ติดลบ และมีทศนิยมไม่เกิน 2 ตำแหน่ง")
	}
	if !valid.Decimal(l.ControlAmount, 2) {
		add("controlAmount", "Control Budget ต้องไม่ติดลบ และมีทศนิยมไม่เกิน 2 ตำแหน่ง")
	}
}

func (in *BOQInput) validate(c catalog) error {
	f := valid.Fields{}
	f.Check(in.ProjectID != uuid.Nil, "projectId", "โปรดเลือกโครงการ")
	in.OverPriceReason = strings.TrimSpace(in.OverPriceReason)
	f.Check(len(in.OverPriceReason) <= 3000, "overPriceReason", "เหตุผลยาวเกินไป")
	f.Check(len(in.Lines) > 0, "lines", "ต้องมีอย่างน้อย 1 รายการ")
	if len(in.Lines) > maxBOQLines {
		return httpx.Invalid(map[string]string{"lines": "มีได้ไม่เกิน 5,000 รายการ"})
	}
	for i := range in.Lines {
		in.Lines[i].check(c, func(field, message string) { f.Check(false, fmt.Sprintf("lines.%d.%s", i, field), message) })
	}
	return f.Err()
}

func (s *Service) CreateBOQ(w http.ResponseWriter, r *http.Request) error {
	var in BOQInput
	if err := httpx.DecodeUpTo(w, r, maxBOQBody, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var id uuid.UUID
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (id uuid.UUID, err error) {
			c, err := loadCatalog(ctx, tx)
			if err != nil {
				return id, err
			}
			if err := in.validate(c); err != nil {
				return id, err
			}
			var status string
			var hasBudget bool
			err = tx.QueryRow(ctx, `SELECT status, EXISTS (SELECT 1 FROM cost.project_budgets b WHERE b.project_id = p.id) FROM project.projects p WHERE id = $1 FOR UPDATE`, in.ProjectID).
				Scan(&status, &hasBudget)
			switch {
			case errors.Is(err, pgx.ErrNoRows):
				return id, httpx.ErrForbidden
			case err != nil:
				return id, err
			case status == "CLOSED":
				return id, httpx.Invalid(map[string]string{"projectId": "โครงการนี้ปิดแล้ว"})
			case hasBudget:
				return id, httpx.Invalid(map[string]string{"projectId": "โครงการนี้มี Control Budget ที่อนุมัติแล้ว การแก้งบต้องทำผ่าน VO หรือการโอนงบ"})
			}
			err = tx.QueryRow(ctx, `
				INSERT INTO cost.boqs (project_id, revision, over_price_reason, created_by)
				SELECT $1, coalesce(max(revision), 0) + 1, nullif($2, ''), $3 FROM cost.boqs WHERE project_id = $1 RETURNING id`, in.ProjectID, in.OverPriceReason, u.ID).Scan(&id)
			if db.Violates(err, "boqs_one_open") {
				return id, httpx.Invalid(map[string]string{"projectId": "โครงการนี้มี BOQ ที่กำลังจัดทำหรือรออนุมัติอยู่แล้ว"})
			}
			if err != nil {
				return id, err
			}
			if err := saveBOQLines(ctx, tx, id, in.Lines, c); err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docBOQ, id.String(), boqAudit(in))
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondBOQ(w, r, http.StatusCreated, id)
}

func boqAudit(in BOQInput) map[string]any {
	selling, control := decimal.Zero, decimal.Zero
	for _, l := range in.Lines {
		selling, control = selling.Add(l.SellingAmount), control.Add(l.ControlAmount)
	}
	return map[string]any{"lines": len(in.Lines), "selling_total": selling, "control_total": control}
}

func saveBOQLines(ctx context.Context, tx pgx.Tx, id uuid.UUID, lines []BOQLine, c catalog) error {
	b := &pgx.Batch{}
	b.Queue(`DELETE FROM cost.boq_lines WHERE boq_id = $1`, id)
	for i, l := range lines {
		var item *uuid.UUID
		if l.ItemCode != "" {
			found := c.items[l.ItemCode].id
			item = &found
		}
		b.Queue(`INSERT INTO cost.boq_lines (boq_id, line_no, wbs_id, item_id, description, unit, qty, selling_amount, control_amount) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			id, i+1, c.wbs[l.WBSCode], item, l.Description, l.Unit, l.Qty, l.SellingAmount, l.ControlAmount)
	}
	return tx.SendBatch(ctx, b).Close()
}

var errBOQLocked = httpx.NewError(http.StatusConflict, "BOQ_LOCKED", "BOQ อนุมัติและล็อกแล้ว การแก้งบต้องทำผ่าน VO หรือการโอนงบ")

type lockedBOQ struct {
	DocNo, ProjectName string
	ProjectID          uuid.UUID
	Reason             *string
}

func lockBOQ(ctx context.Context, tx pgx.Tx, id, user uuid.UUID, version int) (lockedBOQ, error) {
	var q lockedBOQ
	var status string
	var creator uuid.UUID
	var current int
	err := tx.QueryRow(ctx, `
		SELECT 'BOQ-' || p.code || '-R' || q.revision, p.name, q.project_id, q.over_price_reason, q.status, q.created_by, q.version
		FROM cost.boqs q JOIN project.projects p ON p.id = q.project_id WHERE q.id = $1 FOR UPDATE OF q`, id).
		Scan(&q.DocNo, &q.ProjectName, &q.ProjectID, &q.Reason, &status, &creator, &current)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return q, httpx.ErrNotFound
	case err != nil:
		return q, err
	case status == "APPROVED_LOCKED":
		return q, errBOQLocked
	case creator != user:
		return q, httpx.ErrForbidden
	case current != version || !boqEditable(status):
		return q, httpx.ErrConflict
	}
	return q, nil
}

func (s *Service) UpdateBOQ(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in BOQInput
	if err := httpx.DecodeUpTo(w, r, maxBOQBody, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		q, err := lockBOQ(ctx, tx, id, u.ID, in.Version)
		if err != nil {
			return err
		}
		c, err := loadCatalog(ctx, tx)
		if err != nil {
			return err
		}
		if err := in.validate(c); err != nil {
			return err
		}
		if in.ProjectID != q.ProjectID {
			return httpx.Invalid(map[string]string{"projectId": "ย้าย BOQ ไปโครงการอื่นไม่ได้"})
		}
		if _, err := tx.Exec(ctx, `UPDATE cost.boqs SET over_price_reason = nullif($2, ''), version = version + 1 WHERE id = $1`, id, in.OverPriceReason); err != nil {
			return err
		}
		if err := saveBOQLines(ctx, tx, id, in.Lines, c); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docBOQ, id.String(), boqAudit(in))
	})
	if err != nil {
		return err
	}
	return s.respondBOQ(w, r, http.StatusOK, id)
}

// SubmitBOQ ปฏิเสธเมื่อมีบรรทัดที่ Control Budget สูงกว่าราคาเสนอขายโดยไม่ระบุเหตุผล หรือใช้รหัสที่ถูกปิดหลังบันทึกร่าง (FR-0.1)
func (s *Service) SubmitBOQ(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		q, err := lockBOQ(ctx, tx, id, u.ID, version)
		if err != nil {
			return err
		}
		type problem struct {
			Line      int
			Over      bool
			WBSClosed bool
			ItemOff   bool
		}
		problems, err := db.List[problem](ctx, tx, `
			SELECT * FROM (SELECT l.line_no, l.control_amount > l.selling_amount AND $2, NOT w.is_active, coalesce(i.status <> 'ACTIVE', false)
			  FROM cost.boq_lines l JOIN project.wbs_codes w ON w.id = l.wbs_id LEFT JOIN inventory.items i ON i.id = l.item_id WHERE l.boq_id = $1) x(line_no, over_price, wbs_closed, item_off)
			WHERE over_price OR wbs_closed OR item_off ORDER BY line_no`, id, q.Reason == nil)
		if err != nil {
			return err
		}
		f := valid.Fields{}
		for _, p := range problems {
			key := fmt.Sprintf("lines.%d.", p.Line-1)
			f.Check(!p.Over, key+"controlAmount", "Control Budget สูงกว่าราคาเสนอขาย ต้องระบุเหตุผล")
			f.Check(!p.WBSClosed, key+"wbsCode", "รหัส WBS ถูกปิดใช้แล้ว")
			f.Check(!p.ItemOff, key+"itemCode", "รหัสสินค้าถูกปิดใช้แล้ว")
		}
		if err := f.Err(); err != nil {
			return err
		}
		var control decimal.Decimal
		var overPrice bool
		if err := tx.QueryRow(ctx, `SELECT sum(control_amount), bool_or(control_amount > selling_amount) FROM cost.boq_lines WHERE boq_id = $1`, id).Scan(&control, &overPrice); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE cost.boqs SET status = 'PENDING_APPROVAL', version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		tags := []string{}
		if overPrice {
			tags = append(tags, "OVER_PRICE")
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docBOQ, DocID: id, DocNo: q.DocNo, Title: "Master BOQ " + q.ProjectName, Variant: "ANY",
			ProjectID: &q.ProjectID, Amount: control, RoutedAmount: control, Tags: tags, CreatedBy: u.ID})
	})
	if err != nil {
		return err
	}
	return s.respondBOQ(w, r, http.StatusOK, id)
}

// onBOQDecided ตั้ง Control Budget ต่อ WBS เมื่ออนุมัติ พร้อมบันทึกที่มาใน budget_ledger
func (s *Service) onBOQDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, actor uuid.UUID) error {
	if outcome != approval.Approved {
		_, err := tx.Exec(ctx, `UPDATE cost.boqs SET status = $2, version = version + 1 WHERE id = $1`, id, outcome)
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE cost.boqs SET status = 'APPROVED_LOCKED', version = version + 1 WHERE id = $1`, id); err != nil {
		return err
	}
	_, err := tx.Exec(ctx, `
		WITH opened AS (
		  INSERT INTO cost.project_budgets (project_id, wbs_id, control_budget)
		  SELECT q.project_id, l.wbs_id, sum(l.control_amount) FROM cost.boqs q JOIN cost.boq_lines l ON l.boq_id = q.id WHERE q.id = $1 GROUP BY 1, 2
		  RETURNING project_id, wbs_id, control_budget)
		INSERT INTO cost.budget_ledger (project_id, wbs_id, event, source_type, source_id, delta_control, document_date, posting_date, created_by)
		SELECT project_id, wbs_id, 'BOQ_APPROVED', 'BOQ', $1, control_budget, $2::date, $2::date, $3 FROM opened`, id, db.Today(), actor)
	return err
}
