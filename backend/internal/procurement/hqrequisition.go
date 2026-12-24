package procurement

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
	"ecms/backend/internal/cost"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/notify"
	"ecms/backend/internal/platform/valid"
)

const docHQPR = "HQ_PR"

// ใบขอซื้อเติมคลังตัดงบคลังกลางตั้งแต่ส่งอนุมัติ (FR-3.2) และคืนงบเมื่อส่งกลับหรือไม่อนุมัติ

type HQRequisitionInput struct {
	NeededBy string      `json:"neededBy"`
	Purpose  string      `json:"purpose"`
	Lines    []LineInput `json:"lines"`
	Version  int         `json:"version"`
}

func (in *HQRequisitionInput) validate() error {
	f := valid.Fields{}
	f.Check(valid.Date(in.NeededBy), "neededBy", "โปรดระบุวันที่ต้องการใช้")
	f.Text(&in.Purpose, "purpose", "โปรดระบุวัตถุประสงค์")
	checkLines(f, in.Lines)
	return f.Err()
}

func checkLines(f valid.Fields, lines []LineInput) {
	f.Check(len(lines) > 0, "lines", "ต้องมีอย่างน้อย 1 รายการ")
	seen := map[uuid.UUID]bool{}
	for i, l := range lines {
		f.Check(l.Qty.Sign() > 0 && valid.Decimal(l.Qty, 4), fmt.Sprintf("lines.%d.qty", i), "จำนวนต้องมากกว่า 0 และมีทศนิยมไม่เกิน 4 ตำแหน่ง")
		f.Check(!seen[l.ItemID], fmt.Sprintf("lines.%d.itemId", i), "มีรายการนี้แล้ว โปรดรวมเป็นบรรทัดเดียว")
		seen[l.ItemID] = true
	}
}

type HQSummary struct {
	ID         uuid.UUID        `json:"id"`
	DocNo      string           `json:"docNo"`
	Purpose    string           `json:"purpose"`
	NeededBy   string           `json:"neededBy"`
	Total      *decimal.Decimal `json:"total"`
	OverBudget bool             `json:"overBudget"`
	Status     string           `json:"status"`
	CreatedBy  string           `json:"createdBy"`
	BySystem   bool             `json:"bySystem"`
	CreatedAt  time.Time        `json:"createdAt"`
	Version    int              `json:"version"`
	CreatorID  uuid.UUID        `json:"-"`
}

type HQRequisition struct {
	HQSummary
	BudgetYear int                 `json:"budgetYear"`
	CanEdit    bool                `json:"canEdit"`
	Lines      []Line              `json:"lines"`
	Route      *approval.RouteView `json:"route"`
}

const hqSummarySQL = `
	SELECT r.id, r.doc_no, r.purpose, r.needed_by::text, r.total_amount, r.over_budget, r.status, u.display_name, u.is_system, r.created_at, r.version, r.created_by
	FROM procurement.purchase_requisitions r JOIN iam.users u ON u.id = r.created_by WHERE r.kind = 'HQ_REPLENISHMENT'`

func (s *Service) ListHQ(w http.ResponseWriter, r *http.Request) error {
	u := auth.Current(r.Context())
	var out []HQSummary
	err := s.db.InTx(r.Context(), u.Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[HQSummary](r.Context(), tx, hqSummarySQL+` ORDER BY r.created_at DESC, r.id LIMIT 200`)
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

func (s *Service) GetHQ(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondHQ(w, r, http.StatusOK, id)
}

func (s *Service) respondHQ(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var out HQRequisition
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		list, err := db.List[HQSummary](ctx, tx, hqSummarySQL+` AND r.id = $1`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return httpx.ErrNotFound
		}
		out.HQSummary = list[0]
		if err := tx.QueryRow(ctx, `
			SELECT b.year FROM cost.hq_inventory_budgets b JOIN procurement.purchase_requisitions r ON r.hq_budget_id = b.id WHERE r.id = $1`, id).Scan(&out.BudgetYear); err != nil {
			return err
		}
		if out.Lines, err = db.List[Line](ctx, tx, prLinesSQL, id); err != nil {
			return err
		}
		out.Route, err = approval.LatestRoute(ctx, tx, docHQPR, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	out.CanEdit = editable(out.Status) && u.Can("hq_pr", "UPDATE") && (out.CreatorID == u.ID || out.BySystem)
	if u.HidesCost {
		out.Total = nil
		for i := range out.Lines {
			out.Lines[i].UnitPrice, out.Lines[i].Amount = nil, nil
		}
	}
	return httpx.JSON(w, status, out)
}

func (s *Service) CreateHQ(w http.ResponseWriter, r *http.Request) error {
	var in HQRequisitionInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var id uuid.UUID
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (uuid.UUID, error) { return createHQ(ctx, tx, u.ID, in) })
		return err
	})
	if err != nil {
		return err
	}
	return s.respondHQ(w, r, http.StatusCreated, id)
}

func createHQ(ctx context.Context, tx pgx.Tx, user uuid.UUID, in HQRequisitionInput) (id uuid.UUID, err error) {
	budget, err := cost.CurrentHQBudget(ctx, tx)
	if err != nil {
		return id, err
	}
	total, prices, err := priceLines(ctx, tx, RequisitionInput{Lines: in.Lines})
	if err != nil {
		return id, err
	}
	docNo, err := db.NextDocNo(ctx, tx, "HPR")
	if err != nil {
		return id, err
	}
	if err := tx.QueryRow(ctx, `
		INSERT INTO procurement.purchase_requisitions (doc_no, kind, hq_budget_id, needed_by, purpose, total_amount, created_by)
		VALUES ($1, 'HQ_REPLENISHMENT', $2, $3, $4, $5, $6) RETURNING id`, docNo, budget, in.NeededBy, in.Purpose, total, user).Scan(&id); err != nil {
		return id, err
	}
	if err := insertLines(ctx, tx, id, in.Lines, prices); err != nil {
		return id, err
	}
	return id, audit.Write(ctx, tx, user, "CREATE", docHQPR, id.String(), map[string]any{"doc_no": docNo, "total": total})
}

type lockedHQ struct {
	DocNo, Purpose string
	BudgetID       uuid.UUID
	Total          decimal.Decimal
	Creator        uuid.UUID
}

func lockHQ(ctx context.Context, tx pgx.Tx, id, user uuid.UUID, version int) (pr lockedHQ, err error) {
	var status string
	var current int
	err = tx.QueryRow(ctx, `
		SELECT doc_no, purpose, hq_budget_id, total_amount, created_by, status, version FROM procurement.purchase_requisitions
		WHERE id = $1 AND kind = 'HQ_REPLENISHMENT' FOR UPDATE`, id).Scan(&pr.DocNo, &pr.Purpose, &pr.BudgetID, &pr.Total, &pr.Creator, &status, &current)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return pr, httpx.ErrNotFound
	case err != nil:
		return pr, err
	case pr.Creator != user && pr.Creator != audit.SystemUser:
		return pr, httpx.ErrForbidden
	case current != version || !editable(status):
		return pr, httpx.ErrConflict
	}
	return pr, nil
}

// UpdateHQ แก้ฉบับร่าง ผู้ที่แก้ใบที่ระบบสร้างจะกลายเป็นผู้สร้างแทน SYSTEM กฎ SOD-02 จึงห้ามเขารับของใบนี้
func (s *Service) UpdateHQ(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in HQRequisitionInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		if _, err := lockHQ(ctx, tx, id, u.ID, in.Version); err != nil {
			return err
		}
		total, prices, err := priceLines(ctx, tx, RequisitionInput{Lines: in.Lines})
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE procurement.purchase_requisitions SET needed_by = $2, purpose = $3, total_amount = $4, created_by = $5, version = version + 1 WHERE id = $1`,
			id, in.NeededBy, in.Purpose, total, u.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM procurement.pr_lines WHERE pr_id = $1`, id); err != nil {
			return err
		}
		if err := insertLines(ctx, tx, id, in.Lines, prices); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docHQPR, id.String(), map[string]any{"total": total})
	})
	if err != nil {
		return err
	}
	return s.respondHQ(w, r, http.StatusOK, id)
}

func (s *Service) SubmitHQ(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		pr, err := lockHQ(ctx, tx, id, u.ID, version)
		if err != nil {
			return err
		}
		remaining, err := cost.LockHQRemaining(ctx, tx, pr.BudgetID)
		if err != nil {
			return err
		}
		variant, tags := "IN_BUDGET", []string{}
		over := pr.Total.GreaterThan(remaining)
		if over {
			variant, tags = "OVER_BUDGET", append(tags, tagOverBudget)
		}
		// SRS ไม่ได้กำหนดคีย์รวมยอดของใบเติมคลัง จึงรวมใบที่ขอสินค้าเดียวกัน
		var others decimal.Decimal
		if err := tx.QueryRow(ctx, `
			SELECT coalesce(sum(o.total_amount), 0) FROM procurement.purchase_requisitions o
			WHERE o.kind = 'HQ_REPLENISHMENT' AND o.id <> $1 AND o.status IN ('PENDING_APPROVAL','APPROVED','ORDERED') AND o.submitted_at > `+approval.SplitWindow+`
			  AND EXISTS (SELECT 1 FROM procurement.pr_lines a JOIN procurement.pr_lines b ON b.item_id = a.item_id WHERE a.pr_id = o.id AND b.pr_id = $1)`, id).Scan(&others); err != nil {
			return err
		}
		routed, split, err := approval.SplitRoute(ctx, tx, docHQPR, variant, pr.Total, others)
		if err != nil {
			return err
		}
		if split {
			tags = append(tags, tagSplit)
			if err := approval.LogSplit(ctx, tx, docHQPR, id, pr.DocNo, nil, pr.Total, routed, u.ID); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE procurement.purchase_requisitions SET status = 'PENDING_APPROVAL', over_budget = $2, split_flagged = $3, submitted_at = now(), version = version + 1 WHERE id = $1`,
			id, over, split); err != nil {
			return err
		}
		if err := syncHQBudget(ctx, tx, id); err != nil {
			return err
		}
		if pr.Creator == audit.SystemUser {
			if err := audit.Write(ctx, tx, u.ID, "SUBMIT_FOR_SYSTEM", docHQPR, id.String(), map[string]any{"doc_no": pr.DocNo}); err != nil {
				return err
			}
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{
			DocType: docHQPR, DocID: id, DocNo: pr.DocNo, Title: pr.Purpose, Variant: variant, Amount: pr.Total, RoutedAmount: routed, Tags: tags, CreatedBy: pr.Creator,
		})
	})
	if err != nil {
		return err
	}
	return s.respondHQ(w, r, http.StatusOK, id)
}

func (s *Service) onHQDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, _ uuid.UUID) error {
	if _, err := tx.Exec(ctx, `UPDATE procurement.purchase_requisitions SET status = $2, version = version + 1 WHERE id = $1`, id, outcome); err != nil {
		return err
	}
	return syncHQBudget(ctx, tx, id)
}

// hqConsumption คือยอดที่ใบขอซื้อเติมคลังใช้งบคลังกลาง: ราคาจริงของส่วนที่มี PO อนุมัติแล้ว บวกราคาประมาณการของส่วนที่ยังไม่ออก PO
// including นับ PO ที่กำลังส่งหรือกำลังอนุมัติเป็นอนุมัติแล้ว
func hqConsumption(ctx context.Context, tx pgx.Tx, prID, including uuid.UUID) (amount decimal.Decimal, err error) {
	err = tx.QueryRow(ctx, `
		WITH po AS (
		  SELECT o.id, o.status, o.total_amount FROM procurement.purchase_orders o
		  WHERE o.pr_id = $1 AND (o.id = $2 OR `+effectiveOrder+`)),
		ordered AS (SELECT l.pr_line_id, sum(l.qty) AS qty FROM procurement.po_lines l JOIN po ON po.id = l.po_id GROUP BY 1)
		SELECT CASE WHEN r.status IN ('PENDING_APPROVAL','APPROVED','ORDERED') THEN
		    (SELECT coalesce(sum(round(l.est_unit_price * greatest(l.qty - coalesce(o.qty, 0), 0), 2)), 0)
		     FROM procurement.pr_lines l LEFT JOIN ordered o ON o.pr_line_id = l.id WHERE l.pr_id = r.id)
		  + (SELECT coalesce(sum(CASE WHEN po.status = 'SHORT_CLOSED'
		       THEN (SELECT sum(round(l.unit_price * l.received_qty, 2)) FROM procurement.po_lines l WHERE l.po_id = po.id) ELSE po.total_amount END), 0) FROM po)
		  ELSE 0 END
		FROM procurement.purchase_requisitions r WHERE r.id = $1`, prID, including).Scan(&amount)
	return amount, err
}

// effectiveOrder คือเงื่อนไขของ PO ที่ผูกพันแล้ว รวมใบที่อยู่ระหว่างแก้ไขหลังอนุมัติ
const effectiveOrder = `(o.status IN ('APPROVED','PARTIALLY_RECEIVED','CLOSED','SHORT_CLOSED') OR o.revision > 0 AND o.status IN ('PENDING_APPROVAL','RETURNED'))`

// syncHQBudget ปรับยอดใช้งบคลังกลางให้ตรงกับสถานะล่าสุดของใบขอซื้อและ PO ใบขอซื้อหน้างานไม่ใช้งบนี้จึงถูกข้าม
func syncHQBudget(ctx context.Context, tx pgx.Tx, prID uuid.UUID) error {
	var budget *uuid.UUID
	var before decimal.Decimal
	if err := tx.QueryRow(ctx, `SELECT hq_budget_id, budget_consumed FROM procurement.purchase_requisitions WHERE id = $1 FOR UPDATE`, prID).Scan(&budget, &before); err != nil {
		return err
	}
	if budget == nil {
		return nil
	}
	after, err := hqConsumption(ctx, tx, prID, uuid.Nil)
	if err != nil {
		return err
	}
	if err := cost.ConsumeHQ(ctx, tx, *budget, after.Sub(before)); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE procurement.purchase_requisitions SET budget_consumed = $2 WHERE id = $1`, prID, after)
	return err
}

// DraftReorders สร้างใบขอซื้อเติมคลังฉบับร่างของสินค้าที่ยอดพร้อมจ่ายบวกของที่กำลังจะเข้าต่ำกว่าจุดสั่งซื้อ (FR-3.2) คืนเลขที่ใบ หรือค่าว่างเมื่อไม่มีรายการ
func (s *Service) DraftReorders(ctx context.Context) (docNo string, err error) {
	err = s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtext('procurement.reorder'))`); err != nil {
			return err
		}
		type low struct {
			ItemID uuid.UUID
			Code   string
			Priced bool
			Qty    decimal.Decimal
		}
		items, err := db.List[low](ctx, tx, `
			SELECT b.item_id, i.code, i.reference_price IS NOT NULL, b.reorder_qty
			FROM inventory.stock_balances b JOIN inventory.warehouses w ON w.id = b.warehouse_id AND w.kind = 'HQ' JOIN inventory.items i ON i.id = b.item_id AND i.status = 'ACTIVE'
			WHERE b.reorder_point IS NOT NULL AND b.on_hand - b.reserved + (
			    SELECT coalesce(sum(greatest(l.qty - l.received_qty, 0)), 0) FROM procurement.po_lines l JOIN procurement.purchase_orders o ON o.id = l.po_id
			    WHERE o.deliver_to = w.id AND l.item_id = b.item_id AND (o.status IN ('APPROVED','PARTIALLY_RECEIVED') OR o.revision > 0 AND o.status IN ('PENDING_APPROVAL','RETURNED'))) < b.reorder_point
			  AND NOT EXISTS (SELECT 1 FROM procurement.pr_lines l JOIN procurement.purchase_requisitions r ON r.id = l.pr_id
			    WHERE r.kind = 'HQ_REPLENISHMENT' AND l.item_id = b.item_id AND r.status IN ('DRAFT','PENDING_APPROVAL','RETURNED','APPROVED'))
			ORDER BY i.code`)
		if err != nil {
			return err
		}
		in := HQRequisitionInput{NeededBy: time.Now().In(db.Bangkok).AddDate(0, 0, 14).Format(time.DateOnly)}
		var codes []string
		for _, i := range items {
			if i.Priced { // ไม่มีราคาอ้างอิงจะเลือกเส้นทาง TOA ไม่ได้
				in.Lines = append(in.Lines, LineInput{ItemID: i.ItemID, Qty: i.Qty})
				codes = append(codes, i.Code)
			}
		}
		if len(in.Lines) == 0 {
			return nil
		}
		in.Purpose = "เติมสต็อกถึงจุดสั่งซื้อ " + strings.Join(codes, ", ")
		if len([]rune(in.Purpose)) > 200 {
			in.Purpose = fmt.Sprintf("เติมสต็อกถึงจุดสั่งซื้อ %d รายการ", len(codes))
		}
		id, err := createHQ(ctx, tx, audit.SystemUser, in)
		var known *httpx.Error
		if errors.As(err, &known) && known.Code == "NO_HQ_BUDGET" {
			return nil
		}
		if err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT doc_no FROM procurement.purchase_requisitions WHERE id = $1`, id).Scan(&docNo); err != nil {
			return err
		}
		return notify.Role(ctx, tx, "WAREHOUSE_OFFICER", "REORDER_DRAFT", "ระบบร่างใบขอซื้อเติมคลัง "+docNo, "/hq-requisitions/"+id.String())
	})
	return docNo, err
}
