// Package procurement ดูแลคู่ค้า ใบขอซื้อ ใบสั่งซื้อ และการรับของ
package procurement

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/cost"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
)

const (
	docSitePR = "SITE_PR"

	tagOverBudget = "OVER_BUDGET"
	tagSplit      = "SPLIT_SUSPECTED"
)

type Service struct {
	db        *db.DB
	approvals *approval.Service
}

func NewService(d *db.DB, a *approval.Service) *Service {
	s := &Service{db: d, approvals: a}
	a.Handle(docSitePR, s.onDecided)
	return s
}

type LineInput struct {
	ItemID uuid.UUID       `json:"itemId"`
	Qty    decimal.Decimal `json:"qty"`
}

type RequisitionInput struct {
	ProjectID uuid.UUID   `json:"projectId"`
	WBSID     uuid.UUID   `json:"wbsId"`
	NeededBy  string      `json:"neededBy"`
	Purpose   string      `json:"purpose"`
	Lines     []LineInput `json:"lines"`
	Version   int         `json:"version"`
}

func (in *RequisitionInput) validate() error {
	fields := map[string]string{}
	if in.ProjectID == uuid.Nil {
		fields["projectId"] = "โปรดเลือกโครงการ"
	}
	if in.WBSID == uuid.Nil {
		fields["wbsId"] = "โปรดเลือก WBS"
	}
	if _, err := time.Parse(time.DateOnly, in.NeededBy); err != nil {
		fields["neededBy"] = "โปรดระบุวันที่ต้องการใช้"
	}
	in.Purpose = strings.TrimSpace(in.Purpose)
	if in.Purpose == "" {
		fields["purpose"] = "โปรดระบุวัตถุประสงค์"
	}
	if len(in.Lines) == 0 {
		fields["lines"] = "ต้องมีอย่างน้อย 1 รายการ"
	}
	seen := map[uuid.UUID]bool{}
	for i, l := range in.Lines {
		switch {
		case l.Qty.Sign() <= 0 || !l.Qty.Equal(l.Qty.Round(4)):
			fields[fmt.Sprintf("lines.%d.qty", i)] = "จำนวนต้องมากกว่า 0 และมีทศนิยมไม่เกิน 4 ตำแหน่ง"
		case seen[l.ItemID]:
			fields[fmt.Sprintf("lines.%d.itemId", i)] = "มีรายการนี้แล้ว โปรดรวมเป็นบรรทัดเดียว"
		}
		seen[l.ItemID] = true
	}
	if len(fields) > 0 {
		return httpx.Invalid(fields)
	}
	return nil
}

type Line struct {
	ItemID    uuid.UUID        `json:"itemId"`
	ItemCode  string           `json:"itemCode"`
	ItemName  string           `json:"itemName"`
	Unit      string           `json:"unit"`
	Qty       decimal.Decimal  `json:"qty"`
	UnitPrice *decimal.Decimal `json:"unitPrice"`
	Amount    *decimal.Decimal `json:"amount"`
}

type Summary struct {
	ID          uuid.UUID        `json:"id"`
	DocNo       string           `json:"docNo"`
	ProjectCode string           `json:"projectCode"`
	WBSCode     string           `json:"wbsCode"`
	WBSName     string           `json:"wbsName"`
	Purpose     string           `json:"purpose"`
	NeededBy    string           `json:"neededBy"`
	Total       *decimal.Decimal `json:"total"`
	OverBudget  bool             `json:"overBudget"`
	Status      string           `json:"status"`
	CreatedBy   string           `json:"createdBy"`
	CreatedAt   time.Time        `json:"createdAt"`
}

type Requisition struct {
	Summary
	ProjectID    uuid.UUID           `json:"projectId"`
	WBSID        uuid.UUID           `json:"wbsId"`
	SplitFlagged bool                `json:"splitFlagged"`
	Version      int                 `json:"version"`
	CanEdit      bool                `json:"canEdit"`
	Lines        []Line              `json:"lines"`
	Route        *approval.RouteView `json:"route"`
	creator      uuid.UUID
}

const summarySQL = `
	SELECT r.id, r.doc_no, p.code, w.code, w.name_th, r.purpose, r.needed_by::text, r.total_amount, r.over_budget, r.status, u.display_name, r.created_at
	FROM procurement.purchase_requisitions r
	JOIN project.projects p ON p.id = r.project_id JOIN project.wbs_codes w ON w.id = r.wbs_id JOIN iam.users u ON u.id = r.created_by`

func (s *Service) List(w http.ResponseWriter, r *http.Request) error {
	u := auth.Current(r.Context())
	out := []Summary{}
	err := s.db.InTx(r.Context(), u.Scope, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), summarySQL+` WHERE r.kind = 'SITE' ORDER BY r.created_at DESC, r.id LIMIT 200`)
		if err != nil {
			return err
		}
		out, err = pgx.AppendRows(out, rows, pgx.RowToStructByPos[Summary])
		return err
	})
	if err != nil {
		return err
	}
	if u.HidesCost {
		for i := range out {
			out[i].Total = nil
		}
	}
	return httpx.JSON(w, http.StatusOK, out)
}

func (s *Service) Get(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respond(w, r, http.StatusOK, id)
}

func (s *Service) respond(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	u := auth.Current(r.Context())
	var pr *Requisition
	err := s.db.InTx(r.Context(), u.Scope, func(tx pgx.Tx) (err error) {
		if pr, err = load(r.Context(), tx, id); err != nil {
			return err
		}
		pr.Route, err = approval.LatestRoute(r.Context(), tx, docSitePR, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	pr.CanEdit = pr.creator == u.ID && editable(pr.Status)
	if u.HidesCost {
		pr.Total = nil
		for i := range pr.Lines {
			pr.Lines[i].UnitPrice, pr.Lines[i].Amount = nil, nil
		}
	}
	return httpx.JSON(w, status, pr)
}

func editable(status string) bool { return slices.Contains([]string{"DRAFT", "RETURNED"}, status) }

func load(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*Requisition, error) {
	pr := &Requisition{}
	x := &pr.Summary
	err := tx.QueryRow(ctx, `SELECT q.*, r.project_id, r.wbs_id, r.split_flagged, r.version, r.created_by FROM (`+summarySQL+` WHERE r.id = $1 AND r.kind = 'SITE') q
		JOIN procurement.purchase_requisitions r ON r.id = q.id`, id).
		Scan(&x.ID, &x.DocNo, &x.ProjectCode, &x.WBSCode, &x.WBSName, &x.Purpose, &x.NeededBy, &x.Total, &x.OverBudget, &x.Status, &x.CreatedBy, &x.CreatedAt,
			&pr.ProjectID, &pr.WBSID, &pr.SplitFlagged, &pr.Version, &pr.creator)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT i.id, i.code, i.name || ' ' || i.spec, i.unit, l.qty, l.est_unit_price, l.amount
		FROM procurement.pr_lines l JOIN inventory.items i ON i.id = l.item_id WHERE l.pr_id = $1 ORDER BY l.line_no`, id)
	if err != nil {
		return nil, err
	}
	pr.Lines, err = pgx.CollectRows(rows, pgx.RowToStructByPos[Line])
	return pr, err
}

// Create สร้างใบขอซื้อฉบับร่าง ผู้เรียกส่ง Idempotency-Key เพื่อกันเอกสารซ้ำเมื่อสัญญาณหน้างานหลุดระหว่างส่ง
func (s *Service) Create(w http.ResponseWriter, r *http.Request) error {
	var in RequisitionInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	key := r.Header.Get("Idempotency-Key")
	if key == "" || len(key) > 100 {
		return httpx.NewError(http.StatusBadRequest, "IDEMPOTENCY_KEY", "ต้องส่ง header Idempotency-Key")
	}
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	hash := sha256.Sum256(body)

	ctx, u := r.Context(), auth.Current(r.Context())
	var id uuid.UUID
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `INSERT INTO core.idempotency_keys (user_id, key, request_hash) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, u.ID, key, hash[:])
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			var sameBody bool
			if err := tx.QueryRow(ctx, `SELECT resource_id, request_hash = $3 FROM core.idempotency_keys WHERE user_id = $1 AND key = $2`, u.ID, key, hash[:]).Scan(&id, &sameBody); err != nil {
				return err
			}
			if !sameBody {
				return httpx.NewError(http.StatusConflict, "IDEMPOTENCY_KEY", "Idempotency-Key นี้ใช้กับข้อมูลชุดอื่นไปแล้ว")
			}
			return nil
		}

		if err := requireProject(ctx, tx, in.ProjectID); err != nil {
			return err
		}
		total, prices, err := priceLines(ctx, tx, in)
		if err != nil {
			return err
		}
		docNo, err := db.NextDocNo(ctx, tx, "PR")
		if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO procurement.purchase_requisitions (doc_no, kind, project_id, wbs_id, needed_by, purpose, total_amount, created_by)
			VALUES ($1, 'SITE', $2, $3, $4, $5, $6, $7) RETURNING id`, docNo, in.ProjectID, in.WBSID, in.NeededBy, in.Purpose, total, u.ID).Scan(&id); err != nil {
			return err
		}
		if err := insertLines(ctx, tx, id, in.Lines, prices); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE core.idempotency_keys SET resource_id = $3 WHERE user_id = $1 AND key = $2`, u.ID, key, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "CREATE", docSitePR, id.String(), map[string]any{"doc_no": docNo, "total": total})
	})
	if err != nil {
		return err
	}
	return s.respond(w, r, http.StatusCreated, id)
}

func (s *Service) Update(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in RequisitionInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		if _, err := lockOwn(ctx, tx, id, u.ID, in.Version); err != nil {
			return err
		}
		if err := requireProject(ctx, tx, in.ProjectID); err != nil {
			return err
		}
		total, prices, err := priceLines(ctx, tx, in)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE procurement.purchase_requisitions SET project_id = $2, wbs_id = $3, needed_by = $4, purpose = $5, total_amount = $6, version = version + 1 WHERE id = $1`,
			id, in.ProjectID, in.WBSID, in.NeededBy, in.Purpose, total); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM procurement.pr_lines WHERE pr_id = $1`, id); err != nil {
			return err
		}
		if err := insertLines(ctx, tx, id, in.Lines, prices); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docSitePR, id.String(), map[string]any{"total": total})
	})
	if err != nil {
		return err
	}
	return s.respond(w, r, http.StatusOK, id)
}

func requireProject(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	var active bool
	err := tx.QueryRow(ctx, `SELECT status = 'ACTIVE' FROM project.projects WHERE id = $1`, id).Scan(&active)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.ErrForbidden // FR-1.2: โครงการนอกขอบเขตตอบ 403
	}
	if err == nil && !active {
		return httpx.Invalid(map[string]string{"projectId": "โครงการนี้ไม่ได้เปิดใช้งาน"})
	}
	return err
}

// priceLines คำนวณราคาที่เซิร์ฟเวอร์ เพราะผู้ขอหน้างานมองไม่เห็นราคา ใช้ราคาจาก BOQ ที่อนุมัติแล้วก่อน แล้วจึงใช้ราคาอ้างอิง
func priceLines(ctx context.Context, tx pgx.Tx, in RequisitionInput) (decimal.Decimal, []decimal.Decimal, error) {
	total := decimal.Zero
	prices := make([]decimal.Decimal, len(in.Lines))
	fields := map[string]string{}
	for i, l := range in.Lines {
		var price *decimal.Decimal
		err := tx.QueryRow(ctx, `
			SELECT round(coalesce((
			  SELECT sum(b.control_amount) / sum(b.qty) FROM cost.boq_lines b JOIN cost.boqs q ON q.id = b.boq_id
			  WHERE q.project_id = $1 AND q.status = 'APPROVED_LOCKED' AND b.wbs_id = $2 AND b.item_id = i.id), i.reference_price), 6)
			FROM inventory.items i WHERE i.id = $3 AND i.status = 'ACTIVE'`, in.ProjectID, in.WBSID, l.ItemID).Scan(&price)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			fields[fmt.Sprintf("lines.%d.itemId", i)] = "ไม่พบรหัสสินค้านี้ หรือยังไม่เปิดใช้งาน"
		case err != nil:
			return total, nil, err
		case price == nil:
			fields[fmt.Sprintf("lines.%d.itemId", i)] = "สินค้านี้ยังไม่มีราคาอ้างอิง โปรดแจ้งฝ่ายจัดซื้อ"
		default:
			prices[i] = *price
			total = total.Add(price.Mul(l.Qty).Round(2))
		}
	}
	if len(fields) > 0 {
		return total, nil, httpx.Invalid(fields)
	}
	return total, prices, nil
}

func insertLines(ctx context.Context, tx pgx.Tx, id uuid.UUID, lines []LineInput, prices []decimal.Decimal) error {
	for i, l := range lines {
		if _, err := tx.Exec(ctx, `
			INSERT INTO procurement.pr_lines (pr_id, line_no, item_id, qty, est_unit_price, amount) VALUES ($1, $2, $3, $4, $5, $6)`,
			id, i+1, l.ItemID, l.Qty, prices[i], prices[i].Mul(l.Qty).Round(2)); err != nil {
			return err
		}
	}
	return nil
}

type lockedPR struct {
	DocNo, Purpose   string
	ProjectID, WBSID uuid.UUID
	Total            decimal.Decimal
}

func lockOwn(ctx context.Context, tx pgx.Tx, id, user uuid.UUID, version int) (lockedPR, error) {
	var pr lockedPR
	var status string
	var creator uuid.UUID
	var current int
	err := tx.QueryRow(ctx, `
		SELECT doc_no, purpose, project_id, wbs_id, total_amount, status, created_by, version
		FROM procurement.purchase_requisitions WHERE id = $1 AND kind = 'SITE' FOR UPDATE`, id).
		Scan(&pr.DocNo, &pr.Purpose, &pr.ProjectID, &pr.WBSID, &pr.Total, &status, &creator, &current)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return pr, httpx.ErrNotFound
	case err != nil:
		return pr, err
	case creator != user:
		return pr, httpx.ErrForbidden
	case current != version || !editable(status):
		return pr, httpx.ErrConflict
	}
	return pr, nil
}

// Submit ตรวจงบ ตรวจการซอยใบขอซื้อ แล้วส่งเข้าเส้นทางอนุมัติ TOA #1 หรือ #2
func (s *Service) Submit(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Version int `json:"version"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		pr, err := lockOwn(ctx, tx, id, u.ID, in.Version)
		if err != nil {
			return err
		}
		// ล็อกงบก่อนอ่านใบข้างเคียง ใบขอซื้อของ WBS เดียวกันที่ส่งพร้อมกันจึงเห็นกันเสมอ
		budget, err := cost.Lock(ctx, tx, pr.ProjectID, pr.WBSID)
		if err != nil {
			return err
		}
		over := pr.Total.GreaterThan(budget.Remaining())
		variant, tags := "IN_BUDGET", []string{}
		if over {
			variant, tags = "OVER_BUDGET", append(tags, tagOverBudget)
		}

		routed, split, err := antiSplit(ctx, tx, id, pr, variant)
		if err != nil {
			return err
		}
		if split {
			tags = append(tags, tagSplit)
			if _, err := tx.Exec(ctx, `
				INSERT INTO core.control_exceptions (exception_type, doc_type, doc_id, project_id, reviewer_role, detail, raised_by)
				VALUES ('ANTI_SPLIT', $1, $2, $3, 'INTERNAL_AUDIT', $4, $5)`, docSitePR, id, pr.ProjectID,
				map[string]any{"doc_no": pr.DocNo, "amount": pr.Total, "routed_amount": routed}, u.ID); err != nil {
				return err
			}
		}

		if _, err := tx.Exec(ctx, `
			UPDATE procurement.purchase_requisitions SET status = 'PENDING_APPROVAL', over_budget = $2, split_flagged = $3, submitted_at = now(), version = version + 1 WHERE id = $1`,
			id, over, split); err != nil {
			return err
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{
			DocType: docSitePR, DocID: id, DocNo: pr.DocNo, Title: pr.Purpose, Variant: variant, ProjectID: &pr.ProjectID,
			Amount: pr.Total, RoutedAmount: routed, Tags: tags, CreatedBy: u.ID,
		})
	})
	if err != nil {
		return err
	}
	return s.respond(w, r, http.StatusOK, id)
}

// antiSplit รวมยอดใบขอซื้อของโครงการและ WBS เดียวกันในช่วงเวลาที่กำหนด (SRS 6.2 ข้อ 3)
// split เป็นจริงเมื่อยอดรวมทำให้เส้นทางอนุมัติต่างจากยอดของใบนี้ใบเดียว
func antiSplit(ctx context.Context, tx pgx.Tx, id uuid.UUID, pr lockedPR, variant string) (routed decimal.Decimal, split bool, err error) {
	var others decimal.Decimal
	var mode string
	err = tx.QueryRow(ctx, `
		SELECT coalesce((SELECT sum(o.total_amount) FROM procurement.purchase_requisitions o
		    WHERE o.project_id = $2 AND o.wbs_id = $3 AND o.id <> $1 AND o.status IN ('PENDING_APPROVAL','APPROVED','ORDERED')
		      AND o.submitted_at > now() - make_interval(days => (days.value #>> '{}')::int)), 0), mode.value #>> '{}'
		FROM core.system_control_parameters days, core.system_control_parameters mode
		WHERE days.key = 'anti_split_window_days' AND mode.key = 'anti_split_mode'`, id, pr.ProjectID, pr.WBSID).Scan(&others, &mode)
	if err != nil {
		return pr.Total, false, err
	}
	alone, err := approval.RuleCode(ctx, tx, docSitePR, variant, pr.Total)
	if err != nil {
		return pr.Total, false, err
	}
	combined, err := approval.RuleCode(ctx, tx, docSitePR, variant, pr.Total.Add(others))
	if err != nil || alone == combined {
		return pr.Total, false, err
	}
	if mode == "AUTO_ESCALATE" {
		return pr.Total.Add(others), true, nil
	}
	return pr.Total, true, nil
}

func (s *Service) onDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, _ uuid.UUID) error {
	_, err := tx.Exec(ctx, `UPDATE procurement.purchase_requisitions SET status = $2, version = version + 1 WHERE id = $1`, id, outcome)
	return err
}
