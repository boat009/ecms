package inventory

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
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
)

const (
	docMR         = "MR"
	tagOverBudget = "OVER_BUDGET"
)

var (
	siteStaff      = []string{"SITE_STORE", "SITE_ENGINEER", "FOREMAN"}
	errStockShort  = httpx.NewError(http.StatusConflict, "INSUFFICIENT_STOCK", "ของพร้อมจ่ายในคลังเหลือไม่พอ เพราะเอกสารอื่นใช้หรือจองไปแล้ว")
	errMROverLater = httpx.NewError(http.StatusUnprocessableEntity, "OVER_BUDGET", "งบคงเหลือไม่พอแล้ว โปรดส่งใบเบิกกลับให้ผู้ขอยื่นใหม่ตามเส้นทางเกินงบ")
)

type QtyLine struct {
	ItemID uuid.UUID       `json:"itemId"`
	Qty    decimal.Decimal `json:"qty"`
}

func checkQtyLines(f valid.Fields, lines []QtyLine) {
	f.Check(len(lines) > 0, "lines", "ต้องมีอย่างน้อย 1 รายการ")
	seen := map[uuid.UUID]bool{}
	for i, l := range lines {
		f.Check(l.ItemID != uuid.Nil, fmt.Sprintf("lines.%d.itemId", i), "โปรดเลือกสินค้า")
		f.Check(!seen[l.ItemID], fmt.Sprintf("lines.%d.itemId", i), "มีสินค้านี้แล้ว")
		f.Check(l.Qty.Sign() > 0 && valid.Decimal(l.Qty, 4), fmt.Sprintf("lines.%d.qty", i), "จำนวนต้องมากกว่า 0 และมีทศนิยมไม่เกิน 4 ตำแหน่ง")
		seen[l.ItemID] = true
	}
}

// checkConsumable อุปกรณ์หมุนเวียนใช้ทะเบียนยืมและค่าเช่า (FR-6.2) จึงเบิกหรือโอนด้วยเอกสารนี้ไม่ได้
func checkConsumable(ctx context.Context, tx pgx.Tx, f valid.Fields, lines []QtyLine) error {
	for i, l := range lines {
		var ok bool
		err := tx.QueryRow(ctx, `SELECT item_type = 'CONSUMABLE' FROM inventory.items WHERE id = $1 AND status IN ('ACTIVE','INACTIVE')`, l.ItemID).Scan(&ok)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return err
		}
		f.Check(ok, fmt.Sprintf("lines.%d.itemId", i), "เลือกได้เฉพาะวัสดุสิ้นเปลืองที่เปิดใช้งาน")
	}
	return nil
}

// knownItems กันรหัสที่ไม่มีจริงก่อนสร้างแถวยอดสต็อก
func knownItems(ctx context.Context, tx pgx.Tx, lines []QtyLine) error {
	f := valid.Fields{}
	for i, l := range lines {
		var ok bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM inventory.items WHERE id = $1)`, l.ItemID).Scan(&ok); err != nil {
			return err
		}
		f.Check(ok, fmt.Sprintf("lines.%d.itemId", i), "ไม่พบสินค้านี้")
	}
	return f.Err()
}

type MRInput struct {
	ProjectID uuid.UUID `json:"projectId"`
	WBSID     uuid.UUID `json:"wbsId"`
	Purpose   string    `json:"purpose"`
	NeededBy  string    `json:"neededBy"`
	Lines     []QtyLine `json:"lines"`
	Version   int       `json:"version"`
}

func (in *MRInput) validate() error {
	f := valid.Fields{}
	f.Check(in.ProjectID != uuid.Nil, "projectId", "โปรดเลือกโครงการ")
	f.Check(in.WBSID != uuid.Nil, "wbsId", "โปรดเลือก WBS")
	f.Text(&in.Purpose, "purpose", "โปรดระบุวัตถุประสงค์")
	f.Check(valid.Date(in.NeededBy) && in.NeededBy >= db.Today(), "neededBy", "วันที่ต้องใช้ต้องไม่ก่อนวันนี้")
	checkQtyLines(f, in.Lines)
	return f.Err()
}

// ---- อ่านข้อมูล

type MRSummary struct {
	ID          uuid.UUID        `json:"id"`
	DocNo       string           `json:"docNo"`
	ProjectID   uuid.UUID        `json:"projectId"`
	ProjectCode string           `json:"projectCode"`
	ProjectName string           `json:"projectName"`
	WBSID       uuid.UUID        `json:"wbsId"`
	WBSCode     string           `json:"wbsCode"`
	WBSName     string           `json:"wbsName"`
	Purpose     string           `json:"purpose"`
	NeededBy    string           `json:"neededBy"`
	Total       *decimal.Decimal `json:"total"`
	OverBudget  bool             `json:"overBudget"`
	Status      string           `json:"status"`
	ExpiresAt   *time.Time       `json:"expiresAt"`
	CreatedBy   string           `json:"createdBy"`
	CreatedAt   time.Time        `json:"createdAt"`
	Version     int              `json:"version"`
	CreatorID   uuid.UUID        `json:"-"`
}

type MRLine struct {
	ItemID       uuid.UUID        `json:"itemId"`
	ItemCode     string           `json:"itemCode"`
	ItemName     string           `json:"itemName"`
	Unit         string           `json:"unit"`
	Qty          decimal.Decimal  `json:"qty"`
	AvailableQty *decimal.Decimal `json:"availableQty"`
}

type MaterialRequisition struct {
	MRSummary
	TransferID *uuid.UUID          `json:"transferId"`
	Lines      []MRLine            `json:"lines"`
	Actions    []string            `json:"actions"`
	Route      *approval.RouteView `json:"route"`
}

const mrSummarySQL = `
	SELECT m.id, m.doc_no, p.id, p.code, p.name, w.id, w.code, w.name_th, m.purpose, coalesce(m.needed_by::text, ''), m.total_cost, m.over_budget, m.status,
	  CASE WHEN m.status = 'APPROVED_RESERVED' THEN (SELECT min(r.expires_at) FROM inventory.stock_reservations r JOIN inventory.mr_lines l ON l.id = r.mr_line_id WHERE l.mr_id = m.id) END,
	  u.display_name, m.created_at, m.version, m.created_by
	FROM inventory.material_requisitions m JOIN project.projects p ON p.id = m.project_id JOIN project.wbs_codes w ON w.id = m.wbs_id JOIN iam.users u ON u.id = m.created_by`

func (s *Service) ListMRs(w http.ResponseWriter, r *http.Request) error {
	u := auth.Current(r.Context())
	var out []MRSummary
	err := s.db.InTx(r.Context(), u.Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[MRSummary](r.Context(), tx, mrSummarySQL+` ORDER BY m.created_at DESC, m.id LIMIT 300`)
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

func (s *Service) GetMR(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondMR(w, r, http.StatusOK, id)
}

func (s *Service) respondMR(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var m MaterialRequisition
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		list, err := db.List[MRSummary](ctx, tx, mrSummarySQL+` WHERE m.id = $1`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return httpx.ErrNotFound
		}
		m.MRSummary = list[0]
		blind, err := counting(ctx, tx, u.ID)
		if err != nil {
			return err
		}
		if m.Lines, err = db.List[MRLine](ctx, tx, `
			SELECT i.id, i.code, i.name || ' ' || i.spec, i.unit, l.qty, CASE WHEN m.from_warehouse <> ALL ($2) THEN coalesce(b.on_hand - b.reserved, 0) END
			FROM inventory.mr_lines l JOIN inventory.material_requisitions m ON m.id = l.mr_id JOIN inventory.items i ON i.id = l.item_id
			LEFT JOIN inventory.stock_balances b ON b.warehouse_id = m.from_warehouse AND b.item_id = l.item_id AND b.wbs_id IS NULL
			WHERE l.mr_id = $1 ORDER BY l.line_no`, id, blind); err != nil {
			return err
		}
		if err := tx.QueryRow(ctx, `SELECT (SELECT id FROM inventory.stock_transfer_orders WHERE mr_id = $1)`, id).Scan(&m.TransferID); err != nil {
			return err
		}
		m.Route, err = approval.LatestRoute(ctx, tx, docMR, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	if u.HidesCost {
		m.Total = nil
	}
	m.Actions = mrActions(u, m.Status, m.ProjectID, m.CreatorID)
	return httpx.JSON(w, status, m)
}

func mrActions(u *auth.User, status string, project, creator uuid.UUID) []string {
	out := []string{}
	draft := status == "DRAFT" || status == "RETURNED"
	if draft && u.ID == creator {
		out = append(out, "EDIT", "SUBMIT")
	}
	if (draft || status == "APPROVED_RESERVED") && canCancel(u, project, creator) {
		out = append(out, "CANCEL")
	}
	if status == "APPROVED_RESERVED" && u.HasRole("WAREHOUSE_OFFICER") {
		out = append(out, "SHIP")
	}
	return out
}

func canCancel(u *auth.User, project, creator uuid.UUID) bool {
	return u.ID == creator || u.HasRole("PM") && u.Scope.Includes(project)
}

// ---- เขียนข้อมูล

type lockedMR struct {
	ID, ProjectID, WBSID, Warehouse, Creator uuid.UUID
	DocNo, Purpose, Status                   string
	OverBudget                               bool
	Total                                    decimal.Decimal
	Version                                  int
	Lines                                    []mrLine
}

type mrLine struct {
	ID, ItemID uuid.UUID
	Qty        decimal.Decimal
}

func lockMR(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*lockedMR, error) {
	m := &lockedMR{ID: id}
	err := tx.QueryRow(ctx, `
		SELECT project_id, wbs_id, from_warehouse, created_by, doc_no, purpose, status, over_budget, total_cost, version
		FROM inventory.material_requisitions WHERE id = $1 FOR UPDATE`, id).
		Scan(&m.ProjectID, &m.WBSID, &m.Warehouse, &m.Creator, &m.DocNo, &m.Purpose, &m.Status, &m.OverBudget, &m.Total, &m.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	m.Lines, err = db.List[mrLine](ctx, tx, `SELECT id, item_id, qty FROM inventory.mr_lines WHERE mr_id = $1 ORDER BY line_no`, id)
	return m, err
}

func (m *lockedMR) keys() []Key {
	keys := make([]Key, len(m.Lines))
	for i, l := range m.Lines {
		keys[i] = Key{WarehouseID: m.Warehouse, ItemID: l.ItemID}
	}
	return keys
}

func (m *lockedMR) setStatus(ctx context.Context, tx pgx.Tx, status string) error {
	_, err := tx.Exec(ctx, `UPDATE inventory.material_requisitions SET status = $2, version = version + 1 WHERE id = $1`, m.ID, status)
	return err
}

func (s *Service) CreateMR(w http.ResponseWriter, r *http.Request) error {
	var in MRInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if !u.HasRole(append(siteStaff, "PM")...) {
		return httpx.ErrForbidden
	}
	var id uuid.UUID
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (id uuid.UUID, err error) {
			if !u.Scope.Includes(in.ProjectID) {
				return id, httpx.Invalid(map[string]string{"projectId": "ไม่พบโครงการนี้"})
			}
			if err := checkMR(ctx, tx, in); err != nil {
				return id, err
			}
			hq, err := centralWarehouse(ctx, tx, "HQ")
			if err != nil {
				return id, err
			}
			docNo, err := db.NextDocNo(ctx, tx, "MR")
			if err != nil {
				return id, err
			}
			if err := tx.QueryRow(ctx, `
				INSERT INTO inventory.material_requisitions (doc_no, project_id, wbs_id, from_warehouse, purpose, needed_by, total_cost, created_by)
				VALUES ($1, $2, $3, $4, $5, $6, 0, $7) RETURNING id`, docNo, in.ProjectID, in.WBSID, hq.ID, in.Purpose, in.NeededBy, u.ID).Scan(&id); err != nil {
				return id, err
			}
			if err := saveMRLines(ctx, tx, id, in.Lines); err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docMR, id.String(), map[string]any{"doc_no": docNo, "lines": in.Lines})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondMR(w, r, http.StatusCreated, id)
}

func checkMR(ctx context.Context, tx pgx.Tx, in MRInput) error {
	f := valid.Fields{}
	if err := checkConsumable(ctx, tx, f, in.Lines); err != nil {
		return err
	}
	var budget bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cost.project_budgets WHERE project_id = $1 AND wbs_id = $2)`, in.ProjectID, in.WBSID).Scan(&budget); err != nil {
		return err
	}
	f.Check(budget, "wbsId", "WBS นี้ยังไม่มี Control Budget ในโครงการ")
	return f.Err()
}

func saveMRLines(ctx context.Context, tx pgx.Tx, id uuid.UUID, lines []QtyLine) error {
	if _, err := tx.Exec(ctx, `DELETE FROM inventory.mr_lines WHERE mr_id = $1`, id); err != nil {
		return err
	}
	for i, l := range lines {
		if _, err := tx.Exec(ctx, `INSERT INTO inventory.mr_lines (mr_id, line_no, item_id, qty) VALUES ($1, $2, $3, $4)`, id, i+1, l.ItemID, l.Qty); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) UpdateMR(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in MRInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		m, err := lockMR(ctx, tx, id)
		if err != nil {
			return err
		}
		if m.Creator != u.ID {
			return httpx.ErrForbidden
		}
		if m.Version != in.Version || m.Status != "DRAFT" && m.Status != "RETURNED" {
			return httpx.ErrConflict
		}
		if m.ProjectID != in.ProjectID {
			return httpx.Invalid(map[string]string{"projectId": "เปลี่ยนโครงการของใบเบิกไม่ได้"})
		}
		if err := checkMR(ctx, tx, in); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE inventory.material_requisitions SET wbs_id = $2, purpose = $3, needed_by = $4, version = version + 1 WHERE id = $1`, id, in.WBSID, in.Purpose, in.NeededBy); err != nil {
			return err
		}
		if err := saveMRLines(ctx, tx, id, in.Lines); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docMR, id.String(), map[string]any{"doc_no": m.DocNo, "lines": in.Lines})
	})
	if err != nil {
		return err
	}
	return s.respondMR(w, r, http.StatusOK, id)
}

// price คิดมูลค่าของที่จะเบิกจากต้นทุนเฉลี่ยขณะนี้ และแจ้งรายการที่ของไม่พอพร้อมจำนวนที่เบิกได้ ต้องล็อกสต็อกก่อน
func price(ctx context.Context, tx pgx.Tx, keys []Key, qty []decimal.Decimal, advice string) (values []decimal.Decimal, total decimal.Decimal, err error) {
	f := valid.Fields{}
	for i, k := range keys {
		b, err := lockBalance(ctx, tx, k)
		if err != nil {
			return nil, total, err
		}
		if qty[i].GreaterThan(b.available()) {
			short := qty[i].Sub(b.available())
			f.Check(false, fmt.Sprintf("lines.%d.qty", i), fmt.Sprintf(advice, b.available().String(), short.String()))
			values = append(values, decimal.Zero)
			continue
		}
		_, value, err := b.Take(qty[i])
		if err != nil {
			return nil, total, err
		}
		values, total = append(values, value), total.Add(value)
	}
	return values, total, f.Err()
}

func (m *lockedMR) price(ctx context.Context, tx pgx.Tx) ([]decimal.Decimal, decimal.Decimal, error) {
	qty := make([]decimal.Decimal, len(m.Lines))
	for i, l := range m.Lines {
		qty[i] = l.Qty
	}
	return price(ctx, tx, m.keys(), qty, "คลัง HQ มีของพร้อมจ่าย %s โปรดเบิกเท่าที่มี แล้วเปิดใบขอซื้ออีก %s")
}

func (s *Service) SubmitMR(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		m, err := lockMR(ctx, tx, id)
		if err != nil {
			return err
		}
		if m.Creator != u.ID {
			return httpx.ErrForbidden
		}
		if m.Version != version || m.Status != "DRAFT" && m.Status != "RETURNED" {
			return httpx.ErrConflict
		}
		budget, err := cost.Lock(ctx, tx, m.ProjectID, m.WBSID)
		if err != nil {
			return err
		}
		if err := lockKeys(ctx, tx, false, m.keys()); err != nil {
			return err
		}
		_, total, err := m.price(ctx, tx)
		if err != nil {
			return err
		}
		variant, tags := "IN_BUDGET", []string{}
		over := total.GreaterThan(budget.Remaining())
		if over {
			variant, tags = "OVER_BUDGET", append(tags, tagOverBudget)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE inventory.material_requisitions SET status = 'PENDING_APPROVAL', total_cost = $2, over_budget = $3, version = version + 1 WHERE id = $1`, id, total, over); err != nil {
			return err
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{
			DocType: docMR, DocID: id, DocNo: m.DocNo, Title: m.Purpose, Variant: variant, ProjectID: &m.ProjectID, Amount: total, RoutedAmount: total, Tags: tags, CreatedBy: u.ID,
		})
	})
	if err != nil {
		return err
	}
	return s.respondMR(w, r, http.StatusOK, id)
}

// onMRDecided จองสต็อกและบันทึก Committed ทันทีที่อนุมัติ (FR-3.7 ข้อ 1) ตรวจของและงบซ้ำ เพราะเอกสารอื่นอาจใช้ไปแล้วระหว่างรออนุมัติ
func (s *Service) onMRDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, actor uuid.UUID) error {
	m, err := lockMR(ctx, tx, id)
	if err != nil {
		return err
	}
	if outcome != approval.Approved {
		return m.setStatus(ctx, tx, outcome)
	}
	budget, err := cost.Lock(ctx, tx, m.ProjectID, m.WBSID)
	if err != nil {
		return err
	}
	if err := lockKeys(ctx, tx, false, m.keys()); err != nil {
		return err
	}
	values, total, err := m.price(ctx, tx)
	if isInvalid(err) {
		return errStockShort
	}
	if err != nil {
		return err
	}
	if !m.OverBudget && total.GreaterThan(budget.Remaining()) {
		return errMROverLater
	}
	for i, k := range m.keys() {
		if err := addReservation(ctx, tx, "mr_line_id", m.Lines[i].ID, k, m.Lines[i].Qty, values[i], values[i]); err != nil {
			return err
		}
	}
	if err := postToday(ctx, tx, cost.Entry{ProjectID: m.ProjectID, WBSID: m.WBSID, Event: "RESERVE", SourceType: docMR, SourceID: id, Committed: total, By: actor}); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE inventory.material_requisitions SET status = 'APPROVED_RESERVED', total_cost = $2, approved_at = now(), version = version + 1 WHERE id = $1`, id, total); err != nil {
		return err
	}
	return notify.Role(ctx, tx, "WAREHOUSE_OFFICER", "MR_APPROVED", "ใบเบิกรอจัดส่ง "+m.DocNo, "/material-requisitions/"+id.String())
}

func isInvalid(err error) bool {
	var e *httpx.Error
	return errors.As(err, &e) && len(e.Fields) > 0
}

func postToday(ctx context.Context, tx pgx.Tx, e cost.Entry) error {
	e.DocumentDate, e.PostingDate = db.Today(), db.Today()
	_, err := cost.Post(ctx, tx, e)
	return err
}

// addReservation จองของให้บรรทัดหนึ่งของใบเบิกหรือใบโอน column เป็นค่าคงที่ในโค้ดเท่านั้น
func addReservation(ctx context.Context, tx pgx.Tx, column string, line uuid.UUID, k Key, qty, value, committed decimal.Decimal) error {
	if _, err := tx.Exec(ctx, `
		INSERT INTO inventory.stock_reservations (`+column+`, warehouse_id, item_id, wbs_id, qty, unit_cost, committed_amount, expires_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7, now() + make_interval(days => (SELECT (value #>> '{}')::int FROM core.system_control_parameters WHERE key = 'reservation_expiry_days')))`,
		line, k.WarehouseID, k.ItemID, k.WBSID, qty, value.Div(qty).Round(6), committed); err != nil {
		return err
	}
	return reserve(ctx, tx, k, qty)
}

// closeReservations ปิดการจองของเอกสารและคืนยอด Committed ที่บันทึกไว้ตอนจอง ถ้าเป็นการปล่อยจอง ของกลับเป็นยอดพร้อมจ่าย
func closeReservations(ctx context.Context, tx pgx.Tx, where string, doc uuid.UUID, status string) (committed decimal.Decimal, err error) {
	type held struct {
		ID, WarehouseID, ItemID uuid.UUID
		WBSID                   *uuid.UUID
		Qty, Committed          decimal.Decimal
	}
	list, err := db.List[held](ctx, tx, `
		SELECT r.id, r.warehouse_id, r.item_id, r.wbs_id, r.qty, r.committed_amount FROM inventory.stock_reservations r
		WHERE r.status = 'ACTIVE' AND `+where+` ORDER BY r.warehouse_id, r.item_id, r.wbs_id FOR UPDATE`, doc)
	if err != nil {
		return committed, err
	}
	for _, h := range list {
		committed = committed.Add(h.Committed)
		if status == "RELEASED" {
			if err := reserve(ctx, tx, Key{h.WarehouseID, h.ItemID, h.WBSID}, h.Qty.Neg()); err != nil {
				return committed, err
			}
		}
		if _, err := tx.Exec(ctx, `UPDATE inventory.stock_reservations SET status = $2 WHERE id = $1`, h.ID, status); err != nil {
			return committed, err
		}
	}
	return committed, nil
}

const (
	ofMR  = `r.mr_line_id IN (SELECT id FROM inventory.mr_lines WHERE mr_id = $1)`
	ofSTO = `r.sto_line_id IN (SELECT id FROM inventory.sto_lines WHERE sto_id = $1)`
)

// release ปล่อยการจองและคืน Committed ให้โครงการ (FR-3.7 ข้อ 1) ใช้ได้แม้คลังกำลังตรวจนับ เพราะไม่ได้ขยับของ
func (m *lockedMR) release(ctx context.Context, tx pgx.Tx, status string, by uuid.UUID) error {
	if m.Status == "APPROVED_RESERVED" {
		if _, err := cost.Lock(ctx, tx, m.ProjectID, m.WBSID); err != nil {
			return err
		}
		committed, err := closeReservations(ctx, tx, ofMR, m.ID, "RELEASED")
		if err != nil {
			return err
		}
		if err := postToday(ctx, tx, cost.Entry{ProjectID: m.ProjectID, WBSID: m.WBSID, Event: "RELEASE", SourceType: docMR, SourceID: m.ID, Committed: committed.Neg(), By: by}); err != nil {
			return err
		}
	}
	return m.setStatus(ctx, tx, status)
}

func (s *Service) CancelMR(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		m, err := lockMR(ctx, tx, id)
		if err != nil {
			return err
		}
		if !canCancel(u, m.ProjectID, m.Creator) {
			return httpx.ErrForbidden
		}
		if m.Version != version || !slices.Contains([]string{"DRAFT", "RETURNED", "APPROVED_RESERVED"}, m.Status) {
			return httpx.ErrConflict
		}
		if err := m.release(ctx, tx, "CANCELLED", u.ID); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "CANCEL", docMR, id.String(), map[string]any{"doc_no": m.DocNo, "from": m.Status})
	})
	if err != nil {
		return err
	}
	return s.respondMR(w, r, http.StatusOK, id)
}

// ReleaseExpired ปล่อยการจองที่เกิน reservation_expiry_days โดยยังไม่จัดส่ง คืนจำนวนเอกสารที่ปล่อย
func (s *Service) ReleaseExpired(ctx context.Context) (int, error) {
	type doc struct {
		ID   uuid.UUID
		IsMR bool
	}
	var due []doc
	if err := s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) (err error) {
		due, err = db.List[doc](ctx, tx, `
			SELECT DISTINCT coalesce(m.mr_id, t.sto_id), m.mr_id IS NOT NULL FROM inventory.stock_reservations r
			LEFT JOIN inventory.mr_lines m ON m.id = r.mr_line_id LEFT JOIN inventory.sto_lines t ON t.id = r.sto_line_id
			WHERE r.status = 'ACTIVE' AND r.expires_at <= now()`)
		return err
	}); err != nil {
		return 0, err
	}
	for i, d := range due {
		if err := s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
			if d.IsMR {
				return expireMR(ctx, tx, d.ID)
			}
			return expireTransfer(ctx, tx, d.ID)
		}); err != nil {
			return i, err
		}
	}
	return len(due), nil
}

func expireMR(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	m, err := lockMR(ctx, tx, id)
	if err != nil || m.Status != "APPROVED_RESERVED" { // จัดส่งหรือยกเลิกไปก่อนแล้ว
		return err
	}
	if err := m.release(ctx, tx, "AUTO_RELEASED", audit.SystemUser); err != nil {
		return err
	}
	if err := notify.User(ctx, tx, m.Creator, "MR_AUTO_RELEASED", "ใบเบิกหมดเวลาจองและถูกปล่อยของคืน "+m.DocNo, "/material-requisitions/"+id.String()); err != nil {
		return err
	}
	return audit.Write(ctx, tx, audit.SystemUser, "AUTO_RELEASE", docMR, id.String(), map[string]any{"doc_no": m.DocNo})
}

type ShipInput struct {
	Freight      decimal.Decimal `json:"freight"`
	DocumentDate string          `json:"documentDate"`
	Version      int             `json:"version"`
}

func (in ShipInput) validate() error {
	f := valid.Fields{}
	f.Check(valid.Decimal(in.Freight, 2), "freight", "ค่าขนส่งต้องไม่ติดลบและมีทศนิยมไม่เกิน 2 ตำแหน่ง")
	f.Check(valid.Date(in.DocumentDate) && in.DocumentDate <= db.Today(), "documentDate", "ต้องเป็นวันที่ไม่เกินวันนี้")
	return f.Err()
}

// ShipMR จัดส่งทั้งใบเบิก ออกใบโอน และย้ายของพร้อมค่าขนส่งไปคลังระหว่างทาง
func (s *Service) ShipMR(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in ShipInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if !u.HasRole("WAREHOUSE_OFFICER") {
		return httpx.ErrForbidden
	}
	err = s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		m, err := lockMR(ctx, tx, id)
		if err != nil {
			return err
		}
		if m.Version != in.Version || m.Status != "APPROVED_RESERVED" {
			return httpx.ErrConflict
		}
		site, err := siteWarehouse(ctx, tx, m.ProjectID)
		if err != nil {
			return err
		}
		docNo, err := db.NextDocNo(ctx, tx, "STO")
		if err != nil {
			return err
		}
		var sto uuid.UUID
		if err := tx.QueryRow(ctx, `
			INSERT INTO inventory.stock_transfer_orders (doc_no, kind, stock_movement_type, mr_id, from_warehouse, to_warehouse, to_wbs_id, reason, status, created_by)
			VALUES ($1, 'HQ_TO_SITE', 'CONSUMABLE', $2, $3, $4, $5, $6, 'APPROVED', $7) RETURNING id`, docNo, id, m.Warehouse, site.ID, m.WBSID, m.Purpose, u.ID).Scan(&sto); err != nil {
			return err
		}
		for i, l := range m.Lines {
			if _, err := tx.Exec(ctx, `INSERT INTO inventory.sto_lines (sto_id, line_no, item_id, qty) VALUES ($1, $2, $3, $4)`, sto, i+1, l.ItemID, l.Qty); err != nil {
				return err
			}
		}
		t, err := lockTransfer(ctx, tx, sto)
		if err != nil {
			return err
		}
		if err := t.ship(ctx, tx, u, in); err != nil {
			return err
		}
		if _, err := closeReservations(ctx, tx, ofMR, id, "SHIPPED"); err != nil {
			return err
		}
		if err := m.setStatus(ctx, tx, "SHIPPED"); err != nil {
			return err
		}
		if err := notify.User(ctx, tx, m.Creator, "MR_SHIPPED", "คลัง HQ จัดส่งแล้ว "+m.DocNo, "/transfers/"+sto.String()); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "SHIP", docMR, id.String(), map[string]any{"doc_no": m.DocNo, "sto": docNo, "freight": in.Freight})
	})
	if err != nil {
		return err
	}
	return s.respondMR(w, r, http.StatusOK, id)
}

func (in ShipInput) doc(ctx context.Context, tx pgx.Tx, id, by uuid.UUID) (Doc, error) {
	posting, err := finance.PostingDate(ctx, tx, in.DocumentDate)
	return Doc{Type: docSTO, ID: id, DocumentDate: in.DocumentDate, PostingDate: posting, By: by}, err
}
