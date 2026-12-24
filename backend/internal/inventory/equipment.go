package inventory

import (
	"context"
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
	"ecms/backend/internal/finance"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/notify"
	"ecms/backend/internal/platform/valid"
	"ecms/backend/internal/site"
)

const docEquipment = "EQUIPMENT_REQUEST"

// EquipmentInput ขอยืมจากคลัง HQ (HQ_TO_SITE) หรือส่งคืน (SITE_TO_HQ)
// ใบยืมระบุสินค้าและวันคาดว่าจะคืน ใบคืนอ้างแถวในทะเบียนของไซต์ (FR-6.2)
type EquipmentInput struct {
	Kind            string          `json:"kind"`
	ProjectID       uuid.UUID       `json:"projectId"`
	WBSID           *uuid.UUID      `json:"wbsId"`
	PlannedReturnOn *string         `json:"plannedReturnOn"`
	Reason          string          `json:"reason"`
	Lines           []EquipmentLine `json:"lines"`
	Version         int             `json:"version"`
}

type EquipmentLine struct {
	ItemID    *uuid.UUID      `json:"itemId"`
	HoldingID *uuid.UUID      `json:"holdingId"`
	Qty       decimal.Decimal `json:"qty"`
}

func (in *EquipmentInput) validate() error {
	f := valid.Fields{}
	borrow := in.Kind == kindHQToSite
	f.Check(borrow || in.Kind == kindSiteToHQ, "kind", "เลือกยืมหรือส่งคืน")
	f.Check(in.ProjectID != uuid.Nil, "projectId", "โปรดเลือกโครงการ")
	if borrow {
		f.Check(in.WBSID != nil, "wbsId", "โปรดเลือก WBS ที่รับค่าเช่า")
		f.Check(in.PlannedReturnOn != nil && valid.Date(*in.PlannedReturnOn) && *in.PlannedReturnOn > db.Today(), "plannedReturnOn", "วันคาดว่าจะคืนต้องหลังวันนี้")
	} else {
		in.WBSID, in.PlannedReturnOn = nil, nil
	}
	f.Text(&in.Reason, "reason", "โปรดระบุเหตุผล")
	f.Check(len(in.Lines) > 0, "lines", "ต้องมีอย่างน้อย 1 รายการ")
	seen := map[uuid.UUID]bool{}
	for i, l := range in.Lines {
		id, field := l.ItemID, fmt.Sprintf("lines.%d.itemId", i)
		if !borrow {
			id, field = l.HoldingID, fmt.Sprintf("lines.%d.holdingId", i)
		}
		if f.Check(id != nil, field, "โปรดเลือกอุปกรณ์"); id != nil {
			f.Check(!seen[*id], field, "มีรายการนี้แล้ว")
			seen[*id] = true
		}
		f.Check(l.Qty.Sign() > 0 && valid.Decimal(l.Qty, 4), fmt.Sprintf("lines.%d.qty", i), "จำนวนต้องมากกว่า 0 และมีทศนิยมไม่เกิน 4 ตำแหน่ง")
	}
	return f.Err()
}

// ---- อ่านข้อมูล

type EquipmentSummary struct {
	ID              uuid.UUID  `json:"id"`
	DocNo           string     `json:"docNo"`
	Kind            string     `json:"kind"`
	ProjectID       uuid.UUID  `json:"projectId"`
	ProjectCode     string     `json:"projectCode"`
	ProjectName     string     `json:"projectName"`
	WBSID           *uuid.UUID `json:"wbsId"`
	WBSCode         *string    `json:"wbsCode"`
	Reason          string     `json:"reason"`
	PlannedReturnOn *string    `json:"plannedReturnOn"`
	Items           string     `json:"items"`
	Status          string     `json:"status"`
	ShippedAt       *time.Time `json:"shippedAt"`
	ReceivedAt      *time.Time `json:"receivedAt"`
	CreatedBy       string     `json:"createdBy"`
	CreatedAt       time.Time  `json:"createdAt"`
	Version         int        `json:"version"`
	CreatorID       uuid.UUID  `json:"-"`
}

const equipmentSQL = `
	SELECT t.id, t.doc_no, t.kind, p.id, p.code, p.name, w.id, w.code, t.reason, t.planned_return_on::text,
	  (SELECT string_agg(i.name || ' ' || trim_scale(l.qty) || ' ' || i.unit, ', ' ORDER BY l.line_no) FROM inventory.sto_lines l JOIN inventory.items i ON i.id = l.item_id WHERE l.sto_id = t.id),
	  t.status, t.shipped_at, t.received_at, u.display_name, t.created_at, t.version, t.created_by
	FROM inventory.stock_transfer_orders t JOIN inventory.warehouses fw ON fw.id = t.from_warehouse JOIN inventory.warehouses tw ON tw.id = t.to_warehouse
	JOIN project.projects p ON p.id = coalesce(tw.project_id, fw.project_id) LEFT JOIN project.wbs_codes w ON w.id = t.to_wbs_id JOIN iam.users u ON u.id = t.created_by
	WHERE t.stock_movement_type = 'REUSABLE'`

func (s *Service) ListEquipmentTransfers(w http.ResponseWriter, r *http.Request) error {
	u := auth.Current(r.Context())
	var out []EquipmentSummary
	err := s.db.InTx(r.Context(), u.Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[EquipmentSummary](r.Context(), tx, equipmentSQL+` AND ($1 OR p.id = ANY ($2)) ORDER BY t.created_at DESC, t.id LIMIT 300`, u.Scope.AllProjects, u.Scope.ProjectIDs)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

type EquipmentTransferLine struct {
	ID          uuid.UUID        `json:"id"`
	ItemID      uuid.UUID        `json:"itemId"`
	HoldingID   *uuid.UUID       `json:"holdingId"`
	ItemCode    string           `json:"itemCode"`
	ItemName    string           `json:"itemName"`
	Unit        string           `json:"unit"`
	Qty         decimal.Decimal  `json:"qty"`
	ReceivedQty *decimal.Decimal `json:"receivedQty"`
	OnSiteFrom  *string          `json:"onSiteFrom"`
}

type EquipmentTransfer struct {
	EquipmentSummary
	EstimatedRent  *decimal.Decimal        `json:"estimatedRent"`
	Inspection     *string                 `json:"inspection"`
	InspectionNote *string                 `json:"inspectionNote"`
	InspectedBy    *string                 `json:"inspectedBy"`
	Substitute     bool                    `json:"substitute"`
	Lines          []EquipmentTransferLine `json:"lines"`
	Actions        []string                `json:"actions"`
	Route          *approval.RouteView     `json:"route"`
}

func (s *Service) GetEquipmentTransfer(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondEquipment(w, r, http.StatusOK, id)
}

func (s *Service) respondEquipment(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var t EquipmentTransfer
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		list, err := db.List[EquipmentSummary](ctx, tx, equipmentSQL+` AND t.id = $1`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 || !u.Scope.Includes(list[0].ProjectID) {
			return httpx.ErrNotFound
		}
		t.EquipmentSummary = list[0]
		if err := tx.QueryRow(ctx, `
			SELECT q.result, nullif(q.note, ''), u.display_name FROM inventory.stock_transfer_orders t LEFT JOIN site.inspection_requests q ON q.id = t.condition_inspection_id
			LEFT JOIN iam.users u ON u.id = q.inspected_by WHERE t.id = $1`, id).Scan(&t.Inspection, &t.InspectionNote, &t.InspectedBy); err != nil {
			return err
		}
		if t.Lines, err = db.List[EquipmentTransferLine](ctx, tx, `
			SELECT l.id, i.id, l.holding_id, i.code, i.name || ' ' || i.spec, i.unit, l.qty, l.received_qty, h.on_site_from::text
			FROM inventory.sto_lines l JOIN inventory.items i ON i.id = l.item_id LEFT JOIN inventory.equipment_holdings h ON h.id = l.holding_id WHERE l.sto_id = $1 ORDER BY l.line_no`, id); err != nil {
			return err
		}
		if t.Kind == kindSiteToHQ {
			return nil
		}
		if !u.HidesCost && slices.Contains([]string{"DRAFT", "RETURNED", "PENDING_APPROVAL"}, t.Status) {
			lines := make([]stoLine, len(t.Lines))
			for i, l := range t.Lines {
				lines[i] = stoLine{ItemID: l.ItemID, Qty: l.Qty}
			}
			estimate, err := estimateRent(ctx, tx, lines, *t.PlannedReturnOn)
			if err == nil {
				t.EstimatedRent = &estimate
			} else if !errors.Is(err, errNoRate) { // ฉบับร่างเปิดดูได้แม้ยังไม่มีอัตรา
				return err
			}
		}
		t.Route, err = approval.LatestRoute(ctx, tx, docEquipment, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	var target *uuid.UUID
	if t.Kind == kindHQToSite {
		target = &t.ProjectID
	}
	var allowed bool
	allowed, t.Substitute = Receiver(u, target)
	t.Actions = t.actions(u, allowed)
	return httpx.JSON(w, status, t)
}

func (t *EquipmentTransfer) actions(u *auth.User, receiver bool) []string {
	out := []string{}
	draft, back := t.Status == "DRAFT" || t.Status == "RETURNED", t.Kind == kindSiteToHQ
	if draft && u.ID == t.CreatorID {
		out = append(out, "EDIT")
		if !back {
			out = append(out, "SUBMIT")
		}
	}
	if draft && back && u.HasRole("QC_ENGINEER") && u.ID != t.CreatorID {
		out = append(out, "INSPECT")
	}
	if (draft || t.Status == "APPROVED") && canCancel(u, t.ProjectID, t.CreatorID) {
		out = append(out, "CANCEL")
	}
	if back && draft && t.Inspection != nil && u.HasRole(siteStaff...) || !back && t.Status == "APPROVED" && u.HasRole("WAREHOUSE_OFFICER") {
		out = append(out, "SHIP")
	}
	if t.Status == "IN_TRANSIT" && receiver && u.ID != t.CreatorID {
		out = append(out, "RECEIVE")
	}
	return out
}

type Holding struct {
	ID              uuid.UUID        `json:"id"`
	ProjectID       uuid.UUID        `json:"projectId"`
	ProjectCode     string           `json:"projectCode"`
	ProjectName     string           `json:"projectName"`
	WBSID           uuid.UUID        `json:"wbsId"`
	WBSCode         string           `json:"wbsCode"`
	ItemID          uuid.UUID        `json:"itemId"`
	ItemCode        string           `json:"itemCode"`
	ItemName        string           `json:"itemName"`
	Unit            string           `json:"unit"`
	Qty             decimal.Decimal  `json:"qty"`
	OnSiteFrom      string           `json:"onSiteFrom"`
	PlannedReturnOn *string          `json:"plannedReturnOn"`
	ReturnedOn      *string          `json:"returnedOn"`
	Status          string           `json:"status"`
	OutTransferID   uuid.UUID        `json:"outTransferId"`
	OutDocNo        string           `json:"outDocNo"`
	RatePerDay      *decimal.Decimal `json:"ratePerDay"`
	Rent            *decimal.Decimal `json:"rent"`
	ChargedUntil    string           `json:"chargedUntil"`
	BookValue       *decimal.Decimal `json:"bookValue"`
}

// ListHoldings คือทะเบียนคุมอุปกรณ์รายไซต์ ของที่ยังอยู่ไซต์แสดงก่อน เกินกำหนดคืนอยู่บนสุด
func (s *Service) ListHoldings(w http.ResponseWriter, r *http.Request) error {
	u := auth.Current(r.Context())
	var out []Holding
	err := s.db.InTx(r.Context(), u.Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[Holding](r.Context(), tx, `
			SELECT h.id, p.id, p.code, p.name, w.id, w.code, i.id, i.code, i.name || ' ' || i.spec, i.unit, h.qty, h.on_site_from::text, t.planned_return_on::text, h.returned_on::text, h.status, t.id, t.doc_no,
			  (SELECT rate_per_day FROM inventory.equipment_rental_rates WHERE item_id = i.id AND status = 'APPROVED' ORDER BY effective_from <= $1::date DESC, abs(effective_from - $1::date) LIMIT 1),
			  (SELECT coalesce(sum(amount), 0) FROM inventory.equipment_charges WHERE holding_id = h.id), h.charged_until::text, h.book_value
			FROM inventory.equipment_holdings h JOIN project.projects p ON p.id = h.project_id JOIN project.wbs_codes w ON w.id = h.wbs_id JOIN inventory.items i ON i.id = h.item_id
			JOIN inventory.stock_transfer_orders t ON t.id = h.out_sto_id
			ORDER BY h.status IN ('RETURNED','LOST'), t.planned_return_on, p.code, i.code, h.id LIMIT 500`, db.Today())
		return err
	})
	if err != nil {
		return err
	}
	if u.HidesCost {
		for i := range out {
			out[i].RatePerDay, out[i].Rent, out[i].BookValue = nil, nil, nil
		}
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// ---- เขียนข้อมูล

func (in EquipmentInput) check(ctx context.Context, tx pgx.Tx) (items []uuid.UUID, err error) {
	f := valid.Fields{}
	items = make([]uuid.UUID, len(in.Lines))
	if in.Kind == kindHQToSite {
		var active, budget bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM project.projects WHERE id = $1 AND status = 'ACTIVE'), EXISTS (SELECT 1 FROM cost.project_budgets WHERE project_id = $1 AND wbs_id = $2)`, in.ProjectID, in.WBSID).Scan(&active, &budget); err != nil {
			return nil, err
		}
		f.Check(active, "projectId", "ไม่พบโครงการนี้หรือโครงการยังไม่เปิดใช้งาน")
		f.Check(budget, "wbsId", "WBS นี้ยังไม่มี Control Budget ในโครงการ")
		for i, l := range in.Lines {
			ok, err := checkReusable(ctx, tx, *l.ItemID)
			if err != nil {
				return nil, err
			}
			f.Check(ok, fmt.Sprintf("lines.%d.itemId", i), "เลือกได้เฉพาะอุปกรณ์หมุนเวียนที่เปิดใช้งาน")
			items[i] = *l.ItemID
		}
		return items, f.Err()
	}
	for i, l := range in.Lines {
		var qty decimal.Decimal
		found, err := db.List[holding](ctx, tx, `
			SELECT id, item_id, project_id, wbs_id, qty, book_value, on_site_from::text, charged_until::text, status FROM inventory.equipment_holdings WHERE id = $1 AND project_id = $2 AND status = 'ON_SITE'`, l.HoldingID, in.ProjectID)
		if err != nil {
			return nil, err
		}
		if len(found) == 0 {
			f.Check(false, fmt.Sprintf("lines.%d.holdingId", i), "อุปกรณ์นี้ไม่ได้อยู่ที่ไซต์แล้ว")
			continue
		}
		items[i], qty = found[0].ItemID, found[0].Qty
		f.Check(l.Qty.LessThanOrEqual(qty), fmt.Sprintf("lines.%d.qty", i), "คืนได้ไม่เกินที่มีในทะเบียน "+qty.String())
	}
	return items, f.Err()
}

func (in EquipmentInput) saveLines(ctx context.Context, tx pgx.Tx, id uuid.UUID, items []uuid.UUID) error {
	b := &pgx.Batch{}
	b.Queue(`DELETE FROM inventory.sto_lines WHERE sto_id = $1`, id)
	for i, l := range in.Lines {
		b.Queue(`INSERT INTO inventory.sto_lines (sto_id, line_no, item_id, holding_id, qty) VALUES ($1, $2, $3, $4, $5)`, id, i+1, items[i], l.HoldingID, l.Qty)
	}
	return tx.SendBatch(ctx, b).Close()
}

func (s *Service) CreateEquipmentTransfer(w http.ResponseWriter, r *http.Request) error {
	var in EquipmentInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	for i := range in.Lines { // ใช้เฉพาะ id ของทิศทางนั้น
		if in.Kind == kindHQToSite {
			in.Lines[i].HoldingID = nil
		} else {
			in.Lines[i].ItemID = nil
		}
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if !u.HasRole(append(slices.Clone(siteStaff), "PM")...) {
		return httpx.ErrForbidden
	}
	var id uuid.UUID
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (id uuid.UUID, err error) {
			if !u.Scope.Includes(in.ProjectID) {
				return id, httpx.Invalid(map[string]string{"projectId": "ไม่พบโครงการนี้"})
			}
			items, err := in.check(ctx, tx)
			if err != nil {
				return id, err
			}
			from, err := centralWarehouse(ctx, tx, "HQ")
			if err != nil {
				return id, err
			}
			to, err := siteWarehouse(ctx, tx, in.ProjectID)
			if err != nil {
				return id, err
			}
			if in.Kind == kindSiteToHQ {
				from, to = to, from
			}
			docNo, err := db.NextDocNo(ctx, tx, "EQ")
			if err != nil {
				return id, err
			}
			if err := tx.QueryRow(ctx, `
				INSERT INTO inventory.stock_transfer_orders (doc_no, kind, stock_movement_type, from_warehouse, to_warehouse, to_wbs_id, planned_return_on, reason, created_by)
				VALUES ($1, $2, 'REUSABLE', $3, $4, $5, $6, $7, $8) RETURNING id`, docNo, in.Kind, from.ID, to.ID, in.WBSID, in.PlannedReturnOn, in.Reason, u.ID).Scan(&id); err != nil {
				return id, err
			}
			if err := in.saveLines(ctx, tx, id, items); err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docEquipment, id.String(), map[string]any{"doc_no": docNo, "kind": in.Kind, "lines": in.Lines})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondEquipment(w, r, http.StatusCreated, id)
}

func (t *lockedTransfer) project() uuid.UUID {
	if t.Kind == kindSiteToHQ {
		return *t.FromProject
	}
	return *t.ToProject
}

func openEquipment(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, version int, statuses ...string) (*lockedTransfer, error) {
	return openMovement(ctx, tx, u, id, true, version, statuses...)
}

// UpdateEquipmentTransfer แก้ฉบับร่าง ผลประเมินสภาพเดิมใช้ไม่ได้แล้ว QC ต้องประเมินใหม่
func (s *Service) UpdateEquipmentTransfer(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in EquipmentInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		t, err := openEquipment(ctx, tx, u, id, in.Version, "DRAFT", "RETURNED")
		if err != nil {
			return err
		}
		if t.Creator != u.ID {
			return httpx.ErrForbidden
		}
		if t.Kind != in.Kind || t.project() != in.ProjectID {
			return httpx.Invalid(map[string]string{"projectId": "เปลี่ยนประเภทหรือโครงการไม่ได้"})
		}
		items, err := in.check(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE inventory.stock_transfer_orders SET to_wbs_id = $2, planned_return_on = $3, reason = $4, status = 'DRAFT', condition_inspection_id = NULL, version = version + 1 WHERE id = $1`,
			id, in.WBSID, in.PlannedReturnOn, in.Reason); err != nil {
			return err
		}
		if err := in.saveLines(ctx, tx, id, items); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docEquipment, id.String(), map[string]any{"doc_no": t.DocNo, "lines": in.Lines})
	})
	if err != nil {
		return err
	}
	return s.respondEquipment(w, r, http.StatusOK, id)
}

// SubmitEquipmentTransfer ส่งใบยืมเข้าอนุมัติตามเส้นทางใบเบิก (TOA #24 หรือ #2) โดยใช้ค่าเช่าประมาณการถึงวันคืนเทียบกับงบคงเหลือ
func (s *Service) SubmitEquipmentTransfer(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		t, err := openEquipment(ctx, tx, u, id, version, "DRAFT", "RETURNED")
		if err != nil {
			return err
		}
		if t.Creator != u.ID {
			return httpx.ErrForbidden
		}
		if t.Kind != kindHQToSite {
			return httpx.ErrConflict
		}
		budget, err := cost.Lock(ctx, tx, *t.ToProject, *t.ToWBS)
		if err != nil {
			return err
		}
		if err := lockKeys(ctx, tx, false, t.keys(t.From, nil)); err != nil {
			return err
		}
		if _, _, err := t.price(ctx, tx); err != nil {
			return err
		}
		var until string
		if err := tx.QueryRow(ctx, `SELECT planned_return_on::text FROM inventory.stock_transfer_orders WHERE id = $1`, id).Scan(&until); err != nil {
			return err
		}
		if until <= db.Today() {
			return httpx.Invalid(map[string]string{"plannedReturnOn": "วันคาดว่าจะคืนต้องหลังวันนี้"})
		}
		rent, err := estimateRent(ctx, tx, t.Lines, until)
		if err != nil {
			return err
		}
		variant, tags := "IN_BUDGET", []string{}
		if rent.GreaterThan(budget.Remaining()) {
			variant, tags = "OVER_BUDGET", append(tags, tagOverBudget)
		}
		if err := t.setStatus(ctx, tx, "PENDING_APPROVAL"); err != nil {
			return err
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{
			DocType: docEquipment, RuleType: docMR, DocID: id, DocNo: t.DocNo, Title: "ยืมอุปกรณ์: " + t.Reason, Variant: variant, ProjectID: t.ToProject, Amount: rent, RoutedAmount: rent, Tags: tags, CreatedBy: u.ID,
		})
	})
	if err != nil {
		return err
	}
	return s.respondEquipment(w, r, http.StatusOK, id)
}

// onEquipmentDecided จองอุปกรณ์ในคลัง HQ ไม่บันทึก Committed เพราะโครงการรับเฉพาะค่าเช่า (O2)
func (s *Service) onEquipmentDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, _ uuid.UUID) error {
	t, err := lockTransfer(ctx, tx, id)
	if err != nil {
		return err
	}
	if outcome == approval.Approved {
		keys := t.keys(t.From, nil)
		if err := lockKeys(ctx, tx, false, keys); err != nil {
			return err
		}
		values, _, err := t.price(ctx, tx)
		if isInvalid(err) {
			return errStockShort
		}
		if err != nil {
			return err
		}
		for i, k := range keys {
			if err := addReservation(ctx, tx, "sto_line_id", t.Lines[i].ID, k, t.Lines[i].Qty, values[i], decimal.Zero); err != nil {
				return err
			}
		}
		if err := notify.Role(ctx, tx, "WAREHOUSE_OFFICER", "EQUIPMENT_APPROVED", "ใบยืมอุปกรณ์รอจัดส่ง "+t.DocNo, t.link()); err != nil {
			return err
		}
	}
	return t.setStatus(ctx, tx, outcome)
}

func (s *Service) CancelEquipmentTransfer(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		t, err := openEquipment(ctx, tx, u, id, version, "DRAFT", "RETURNED", "APPROVED")
		if err != nil {
			return err
		}
		if !canCancel(u, t.project(), t.Creator) {
			return httpx.ErrForbidden
		}
		if err := t.release(ctx, tx, "CANCELLED", u.ID); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "CANCEL", docEquipment, id.String(), map[string]any{"doc_no": t.DocNo, "from": t.Status})
	})
	if err != nil {
		return err
	}
	return s.respondEquipment(w, r, http.StatusOK, id)
}

// InspectEquipment บันทึกผลประเมินสภาพก่อนส่งคืน ของชำรุดก็ส่งคืนได้ แต่ต้องมีรายงานความเสียหายก่อน
func (s *Service) InspectEquipment(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Passed  bool   `json:"passed"`
		Note    string `json:"note"`
		Version int    `json:"version"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	in.Note = strings.TrimSpace(in.Note)
	f := valid.Fields{}
	f.Check(in.Passed || in.Note != "", "note", "โปรดระบุสภาพที่ชำรุด")
	f.Check(len([]rune(in.Note)) <= 500, "note", "ข้อความยาวเกิน 500 ตัวอักษร")
	if err := f.Err(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if !u.HasRole("QC_ENGINEER") {
		return httpx.ErrForbidden
	}
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		t, err := openEquipment(ctx, tx, u, id, in.Version, "DRAFT")
		if err != nil {
			return err
		}
		if t.Kind != kindSiteToHQ {
			return httpx.ErrConflict
		}
		if t.Creator == u.ID {
			return httpx.NewError(http.StatusForbidden, "SOD_00", "ผู้สร้างใบคืนประเมินสภาพของใบตัวเองไม่ได้")
		}
		inspection, err := site.InspectReturn(ctx, tx, site.PurposeEquipmentReturn, t.DocNo, *t.FromProject, nil, in.Passed, in.Note, u.ID, t.Creator)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE inventory.stock_transfer_orders SET condition_inspection_id = $2, version = version + 1 WHERE id = $1`, id, inspection); err != nil {
			return err
		}
		title := "QC พบอุปกรณ์ชำรุด ต้องทำรายงานความเสียหายก่อนส่งคืน " + t.DocNo
		if in.Passed {
			title = "QC ประเมินสภาพผ่าน ส่งคืนได้ " + t.DocNo
		}
		if err := notify.User(ctx, tx, t.Creator, "RETURN_INSPECTED", title, t.link()); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "INSPECT", docEquipment, id.String(), map[string]any{"doc_no": t.DocNo, "passed": in.Passed, "note": in.Note})
	})
	if err != nil {
		return err
	}
	return s.respondEquipment(w, r, http.StatusOK, id)
}

func (s *Service) ShipEquipment(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		DocumentDate string `json:"documentDate"`
		Version      int    `json:"version"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	ship := ShipInput{DocumentDate: in.DocumentDate, Version: in.Version}
	if err := ship.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		t, err := openEquipment(ctx, tx, u, id, in.Version, "DRAFT", "APPROVED")
		if err != nil {
			return err
		}
		if t.Kind == kindSiteToHQ {
			err = t.shipBack(ctx, tx, u, ship)
		} else {
			err = t.shipOut(ctx, tx, u, ship)
		}
		if err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "SHIP", docEquipment, id.String(), map[string]any{"doc_no": t.DocNo})
	})
	if err != nil {
		return err
	}
	return s.respondEquipment(w, r, http.StatusOK, id)
}

func (t *lockedTransfer) shipOut(ctx context.Context, tx pgx.Tx, u *auth.User, in ShipInput) error {
	if !u.HasRole("WAREHOUSE_OFFICER") {
		return httpx.ErrForbidden
	}
	if t.Status != "APPROVED" {
		return httpx.ErrConflict
	}
	if err := t.ship(ctx, tx, u, in); err != nil {
		return err
	}
	if _, err := closeReservations(ctx, tx, ofSTO, t.ID, "SHIPPED"); err != nil {
		return err
	}
	return notify.User(ctx, tx, t.Creator, "EQUIPMENT_SHIPPED", "คลัง HQ จัดส่งอุปกรณ์แล้ว "+t.DocNo, t.link())
}

// shipBack ย้ายอุปกรณ์จากทะเบียนไซต์ไปของระหว่างทาง ค่าเช่ายังเดินจนคลัง HQ รับคืน
func (t *lockedTransfer) shipBack(ctx context.Context, tx pgx.Tx, u *auth.User, in ShipInput) error {
	if !u.HasRole(siteStaff...) || !u.Scope.Includes(*t.FromProject) {
		return httpx.ErrForbidden
	}
	if t.Status != "DRAFT" {
		return httpx.ErrConflict
	}
	if t.Inspection == nil {
		return errNotInspected
	}
	ids := t.holdings()
	if *t.Inspection == "FAILED" {
		var reported bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM inventory.equipment_losses WHERE holding_id = ANY ($1) AND kind = 'DAMAGED' AND status <> 'REJECTED')`, ids).Scan(&reported); err != nil {
			return err
		}
		if !reported {
			return httpx.NewError(http.StatusUnprocessableEntity, "DAMAGE_REPORT_REQUIRED", "QC พบของชำรุด โปรดทำรายงานความเสียหายของรายการในใบคืนนี้ก่อนส่งคืน")
		}
	}
	doc, err := in.doc(ctx, tx, t.ID, u.ID)
	if err != nil {
		return err
	}
	held, err := lockHoldings(ctx, tx, ids...)
	if err != nil {
		return err
	}
	var losing bool // ของที่รออนุมัติว่าสูญหายต้องไม่ถูกส่งคืนพร้อมกัน
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM inventory.equipment_losses WHERE holding_id = ANY ($1) AND kind = 'LOST' AND status = 'PENDING_APPROVAL')`, ids).Scan(&losing); err != nil {
		return err
	}
	if losing {
		return httpx.NewError(http.StatusConflict, "LOSS_PENDING", "มีรายงานสูญหายของรายการนี้รออนุมัติอยู่ โปรดรอผลก่อนส่งคืน")
	}
	transit, err := centralWarehouse(ctx, tx, "IN_TRANSIT")
	if err != nil {
		return err
	}
	moving := t.keys(transit.ID, nil)
	if err := Lock(ctx, tx, moving...); err != nil {
		return err
	}
	for i, l := range t.Lines {
		h := held[*l.HoldingID]
		if h.Status != "ON_SITE" || l.Qty.GreaterThan(h.Qty) {
			return httpx.NewError(http.StatusConflict, "HOLDING_CHANGED", "จำนวนในทะเบียนเปลี่ยนไปแล้ว โปรดแก้ใบคืน")
		}
		if in.DocumentDate < h.OnSiteFrom {
			return httpx.Invalid(map[string]string{"documentDate": "ต้องไม่ก่อนวันที่รับอุปกรณ์เข้าไซต์"})
		}
		if _, err := h.split(ctx, tx, l.Qty); err != nil {
			return err
		}
		if err := Receive(ctx, tx, moving[i], "TRANSIT_IN", l.Qty, h.BookValue, doc); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE inventory.equipment_holdings SET status = 'RETURNING', return_sto_id = $2 WHERE id = $1`, h.ID, t.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE inventory.sto_lines SET material_value = $2, freight_share = 0 WHERE id = $1`, l.ID, h.BookValue); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE inventory.stock_transfer_orders SET status = 'IN_TRANSIT', shipped_by = $2, shipped_at = now(), version = version + 1 WHERE id = $1`, t.ID, u.ID); err != nil {
		return err
	}
	return notify.Role(ctx, tx, "WAREHOUSE_OFFICER", "EQUIPMENT_RETURNING", "อุปกรณ์กำลังส่งคืนคลัง HQ "+t.DocNo, t.link())
}

func (t *lockedTransfer) holdings() []uuid.UUID {
	ids := make([]uuid.UUID, len(t.Lines))
	for i, l := range t.Lines {
		ids[i] = *l.HoldingID
	}
	return ids
}

// EquipmentReceipt ใบคืนหนึ่งใบมีสินค้าเดียวกันได้หลายแถว จึงอ้างบรรทัดของใบโอน ไม่ใช่สินค้า
type EquipmentReceipt struct {
	DocumentDate     string `json:"documentDate"`
	SubstituteReason string `json:"substituteReason"`
	Lines            []struct {
		LineID uuid.UUID       `json:"lineId"`
		Qty    decimal.Decimal `json:"qty"`
	} `json:"lines"`
	Version int `json:"version"`
}

func (in EquipmentReceipt) match(lines []stoLine) ([]decimal.Decimal, error) {
	f := valid.Fields{}
	f.Check(valid.Date(in.DocumentDate) && in.DocumentDate <= db.Today(), "documentDate", "ต้องเป็นวันที่ไม่เกินวันนี้")
	f.Check(len(in.Lines) == len(lines), "lines", "ต้องระบุจำนวนที่รับให้ครบทุกรายการ")
	received := make([]decimal.Decimal, len(lines))
	for i, l := range lines {
		found := false
		for at, x := range in.Lines {
			if x.LineID == l.ID {
				found, received[i] = true, x.Qty
				f.Check(valid.Decimal(x.Qty, 4) && x.Qty.LessThanOrEqual(l.Qty), fmt.Sprintf("lines.%d.qty", at), "รับได้ไม่เกินที่ส่งมา "+l.Qty.String())
			}
		}
		f.Check(found, "lines", "ต้องระบุจำนวนที่รับให้ครบทุกรายการ")
	}
	return received, f.Err()
}

func (s *Service) ReceiveEquipment(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in EquipmentReceipt
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		t, err := openEquipment(ctx, tx, u, id, in.Version, "IN_TRANSIT")
		if err != nil {
			return err
		}
		substitute, err := CheckReceiver(u, t.ToProject, t.Creator, in.SubstituteReason)
		if err != nil {
			return err
		}
		received, err := in.match(t.Lines)
		if err != nil {
			return err
		}
		var shipped string // ก่อนวันส่งไม่ได้ เพราะค่าเช่าเริ่มและจบด้วยวันที่รับ
		if err := tx.QueryRow(ctx, `SELECT min(document_date)::text FROM inventory.stock_movements WHERE source_type = $1 AND source_id = $2`, docSTO, id).Scan(&shipped); err != nil {
			return err
		}
		if in.DocumentDate < shipped {
			return httpx.Invalid(map[string]string{"documentDate": "ต้องไม่ก่อนวันที่ส่งของ"})
		}
		posting, err := finance.PostingDate(ctx, tx, in.DocumentDate)
		if err != nil {
			return err
		}
		doc := Doc{Type: docSTO, ID: id, DocumentDate: in.DocumentDate, PostingDate: posting, By: u.ID}
		var status string
		if t.Kind == kindSiteToHQ {
			status, err = "RECEIVED", t.receiveBack(ctx, tx, received, doc)
		} else {
			status, err = t.receiveOnSite(ctx, tx, received, doc)
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE inventory.stock_transfer_orders SET status = $2, received_by = $3, received_at = now(), version = version + 1 WHERE id = $1`, id, status, u.ID); err != nil {
			return err
		}
		if substitute {
			if err := LogSubstitute(ctx, tx, docSTO, id, t.DocNo, t.ToProject, in.SubstituteReason, u.ID); err != nil {
				return err
			}
		}
		return audit.Write(ctx, tx, u.ID, "RECEIVE", docEquipment, id.String(), map[string]any{"doc_no": t.DocNo, "received": received, "status": status})
	})
	if err != nil {
		return err
	}
	return s.respondEquipment(w, r, http.StatusOK, id)
}

// receiveOnSite เข้าทะเบียนไซต์และเริ่มคิดค่าเช่าตั้งแต่วันที่รับ ของขาดระหว่างส่งเข้าคิวเดียวกับวัสดุ เป็นต้นทุนของ HQ
func (t *lockedTransfer) receiveOnSite(ctx context.Context, tx pgx.Tx, received []decimal.Decimal, doc Doc) (status string, err error) {
	if _, err := cost.Lock(ctx, tx, *t.ToProject, *t.ToWBS); err != nil {
		return "", err
	}
	transit, err := centralWarehouse(ctx, tx, "IN_TRANSIT")
	if err != nil {
		return "", err
	}
	moving := t.keys(transit.ID, nil)
	if err := Lock(ctx, tx, moving...); err != nil {
		return "", err
	}
	status = "RECEIVED"
	for i, l := range t.Lines {
		res, err := ReceiveTransfer(l.Qty, received[i], decimal.Zero, *l.Value, decimal.Zero)
		if err != nil {
			return "", err
		}
		if err := takeExact(ctx, tx, moving[i], "TRANSIT_OUT", received[i], res.ToUninstalled, doc); err != nil {
			return "", err
		}
		if _, err := tx.Exec(ctx, `UPDATE inventory.sto_lines SET received_qty = $2, received_value = $3 WHERE id = $1`, l.ID, received[i], res.ToUninstalled); err != nil {
			return "", err
		}
		if received[i].Sign() > 0 {
			if _, err := tx.Exec(ctx, `
				INSERT INTO inventory.equipment_holdings (item_id, project_id, wbs_id, out_sto_id, qty, book_value, on_site_from, charged_until) VALUES ($1, $2, $3, $4, $5, $6, $7, $7)`,
				l.ItemID, t.ToProject, t.ToWBS, t.ID, received[i], res.ToUninstalled, doc.DocumentDate); err != nil {
				return "", err
			}
		}
		if short := l.Qty.Sub(received[i]); short.Sign() > 0 {
			status = "DISCREPANCY_ON_HOLD"
			if _, err := tx.Exec(ctx, `INSERT INTO inventory.transfer_discrepancies (sto_line_id, missing_qty, value) VALUES ($1, $2, $3)`, l.ID, short, res.Discrepancy); err != nil {
				return "", err
			}
		}
	}
	if status != "RECEIVED" {
		return status, notify.Role(ctx, tx, "WAREHOUSE_OFFICER", "TRANSFER_SHORT", "ไซต์รับอุปกรณ์ไม่ครบ "+t.DocNo, t.link())
	}
	return status, nil
}

// receiveBack คิดค่าเช่าถึงวันรับคืนและคืนของเข้าคลัง HQ ส่วนที่ขาดยังเป็นความรับผิดชอบของไซต์
// จึงกลับไปอยู่ในทะเบียนพร้อมร่างรายงานสูญหายให้ผู้ส่งคืนยื่นต่อ
func (t *lockedTransfer) receiveBack(ctx context.Context, tx pgx.Tx, received []decimal.Decimal, doc Doc) error {
	held, err := lockHoldings(ctx, tx, t.holdings()...)
	if err != nil {
		return err
	}
	transit, err := centralWarehouse(ctx, tx, "IN_TRANSIT")
	if err != nil {
		return err
	}
	moving, target := t.keys(transit.ID, nil), t.keys(t.To, nil)
	if err := Lock(ctx, tx, append(slices.Clone(moving), target...)...); err != nil {
		return err
	}
	for i, l := range t.Lines {
		h := held[*l.HoldingID]
		crossed, err := h.settle(ctx, tx, doc.DocumentDate, doc.By)
		if err != nil {
			return err
		}
		if crossed {
			if err := notify.ProjectPM(ctx, tx, h.ProjectID, "RENTAL_OVER_BUDGET", "ค่าเช่าอุปกรณ์ทำให้ WBS เกินงบ", "/equipment"); err != nil {
				return err
			}
		}
		if err := takeExact(ctx, tx, moving[i], "TRANSIT_OUT", l.Qty, *l.Value, doc); err != nil {
			return err
		}
		missing, arrived := h.ID, decimal.Zero
		if received[i].Sign() > 0 {
			if missing, err = h.split(ctx, tx, received[i]); err != nil {
				return err
			}
			arrived = h.BookValue
			if err := Receive(ctx, tx, target[i], "TRANSFER_RECEIPT", received[i], arrived, doc); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE inventory.equipment_holdings SET status = 'RETURNED', returned_on = $2 WHERE id = $1`, h.ID, doc.DocumentDate); err != nil {
				return err
			}
		} else if _, err := tx.Exec(ctx, `UPDATE inventory.equipment_holdings SET status = 'ON_SITE', return_sto_id = NULL WHERE id = $1`, h.ID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE inventory.sto_lines SET received_qty = $2, received_value = $3 WHERE id = $1`, l.ID, received[i], arrived); err != nil {
			return err
		}
		if missing != uuid.Nil {
			loss := LossInput{HoldingID: missing, Kind: "LOST", Qty: l.Qty.Sub(received[i]), FoundOn: doc.DocumentDate, Reason: "คลัง HQ รับคืนไม่ครบตาม " + t.DocNo}
			id, err := loss.insert(ctx, tx, h.ProjectID, l.Value.Sub(arrived), t.Creator)
			if err != nil {
				return err
			}
			if err := notify.User(ctx, tx, t.Creator, "EQUIPMENT_SHORT", "คลัง HQ รับอุปกรณ์คืนไม่ครบ โปรดยื่นรายงานสูญหาย "+t.DocNo, "/equipment/losses/"+id.String()); err != nil {
				return err
			}
		}
	}
	return nil
}
