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

const (
	docSTO        = "STO"
	docSiteToSite = "SITE_TO_SITE"
	docReturn     = "CONSUMABLE_RETURN"

	kindHQToSite   = "HQ_TO_SITE"
	kindSiteToSite = "SITE_TO_SITE"
	kindSiteToHQ   = "SITE_TO_HQ"
)

var errNotInspected = httpx.NewError(http.StatusUnprocessableEntity, "QC_REQUIRED", "ต้องให้ QC ประเมินสภาพผ่านก่อนส่งคืนคลัง HQ")

// TransferInput สร้างใบโอนข้ามไซต์หรือใบคืนคลัง HQ ใบโอนจาก HQ ไปไซต์เกิดจากการจัดส่งใบเบิกเท่านั้น
type TransferInput struct {
	Kind          string     `json:"kind"`
	FromProjectID uuid.UUID  `json:"fromProjectId"`
	FromWBSID     uuid.UUID  `json:"fromWbsId"`
	ToProjectID   *uuid.UUID `json:"toProjectId"`
	ToWBSID       *uuid.UUID `json:"toWbsId"`
	Reason        string     `json:"reason"`
	Lines         []QtyLine  `json:"lines"`
	Version       int        `json:"version"`
}

func (in *TransferInput) validate() error {
	f := valid.Fields{}
	f.Check(in.Kind == kindSiteToSite || in.Kind == kindSiteToHQ, "kind", "เลือกโอนข้ามไซต์หรือคืนคลัง HQ")
	f.Check(in.FromProjectID != uuid.Nil, "fromProjectId", "โปรดเลือกโครงการต้นทาง")
	f.Check(in.FromWBSID != uuid.Nil, "fromWbsId", "โปรดเลือก WBS ของวัสดุ")
	if in.Kind == kindSiteToSite {
		f.Check(in.ToProjectID != nil, "toProjectId", "โปรดเลือกโครงการปลายทาง")
		f.Check(in.ToProjectID == nil || *in.ToProjectID != in.FromProjectID, "toProjectId", "ปลายทางต้องเป็นคนละโครงการ")
		f.Check(in.ToWBSID != nil, "toWbsId", "โปรดเลือก WBS ปลายทาง")
	} else {
		in.ToProjectID, in.ToWBSID = nil, nil
	}
	f.Text(&in.Reason, "reason", "โปรดระบุเหตุผล")
	checkQtyLines(f, in.Lines)
	return f.Err()
}

// ---- อ่านข้อมูล

type TransferSummary struct {
	ID            uuid.UUID        `json:"id"`
	DocNo         string           `json:"docNo"`
	Kind          string           `json:"kind"`
	MRDocNo       *string          `json:"mrDocNo"`
	FromName      string           `json:"fromName"`
	ToName        string           `json:"toName"`
	Reason        string           `json:"reason"`
	Value         *decimal.Decimal `json:"value"`
	Freight       *decimal.Decimal `json:"freight"`
	Status        string           `json:"status"`
	ShippedAt     *time.Time       `json:"shippedAt"`
	ReceivedAt    *time.Time       `json:"receivedAt"`
	CreatedBy     string           `json:"createdBy"`
	CreatedAt     time.Time        `json:"createdAt"`
	Version       int              `json:"version"`
	MRID          *uuid.UUID       `json:"mrId"`
	FromProjectID *uuid.UUID       `json:"fromProjectId"`
	ToProjectID   *uuid.UUID       `json:"toProjectId"`
	FromWBSID     *uuid.UUID       `json:"fromWbsId"`
	FromWBSCode   *string          `json:"fromWbsCode"`
	ToWBSID       *uuid.UUID       `json:"toWbsId"`
	ToWBSCode     *string          `json:"toWbsCode"`
	CreatorID     uuid.UUID        `json:"-"`
	RequesterID   uuid.UUID        `json:"-"`
}

const transferSQL = `
	SELECT t.id, t.doc_no, t.kind, m.doc_no, fw.name || coalesce(' ' || fp.name, ''), tw.name || coalesce(' ' || tp.name, ''), t.reason,
	  (SELECT sum(material_value) FROM inventory.sto_lines WHERE sto_id = t.id), t.freight_amount, t.status, t.shipped_at, t.received_at, u.display_name, t.created_at, t.version,
	  t.mr_id, fw.project_id, tw.project_id, t.from_wbs_id, fc.code, t.to_wbs_id, tc.code, t.created_by, coalesce(m.created_by, t.created_by)
	FROM inventory.stock_transfer_orders t JOIN inventory.warehouses fw ON fw.id = t.from_warehouse JOIN inventory.warehouses tw ON tw.id = t.to_warehouse
	LEFT JOIN project.projects fp ON fp.id = fw.project_id LEFT JOIN project.projects tp ON tp.id = tw.project_id
	LEFT JOIN project.wbs_codes fc ON fc.id = t.from_wbs_id LEFT JOIN project.wbs_codes tc ON tc.id = t.to_wbs_id
	LEFT JOIN inventory.material_requisitions m ON m.id = t.mr_id JOIN iam.users u ON u.id = t.created_by`

func sees(u *auth.User, projects ...*uuid.UUID) bool {
	return u.Scope.AllProjects || slices.ContainsFunc(projects, func(p *uuid.UUID) bool { return p != nil && u.Scope.Includes(*p) })
}

// ListTransfers คืนใบโอนที่ต้นทางหรือปลายทางอยู่ในขอบเขตของผู้ใช้
// ใบโอนเกี่ยวกับสองโครงการ จึงอ่านด้วย SystemScope แล้วกรองด้วยขอบเขตของผู้ใช้ในคำสั่งเดียวกัน
func (s *Service) ListTransfers(w http.ResponseWriter, r *http.Request) error {
	u := auth.Current(r.Context())
	var out []TransferSummary
	err := s.db.InTx(r.Context(), db.SystemScope, func(tx pgx.Tx) (err error) {
		out, err = db.List[TransferSummary](r.Context(), tx, transferSQL+`
			WHERE t.stock_movement_type = 'CONSUMABLE' AND ($1 OR fw.project_id = ANY ($2) OR tw.project_id = ANY ($2)) ORDER BY t.created_at DESC, t.id LIMIT 300`, u.Scope.AllProjects, u.Scope.ProjectIDs)
		return err
	})
	if err != nil {
		return err
	}
	if u.HidesCost {
		for i := range out {
			out[i].Value, out[i].Freight = nil, nil
		}
	}
	return httpx.JSON(w, http.StatusOK, out)
}

type TransferLine struct {
	ItemID      uuid.UUID        `json:"itemId"`
	ItemCode    string           `json:"itemCode"`
	ItemName    string           `json:"itemName"`
	Unit        string           `json:"unit"`
	Qty         decimal.Decimal  `json:"qty"`
	ReceivedQty *decimal.Decimal `json:"receivedQty"`
	Value       *decimal.Decimal `json:"value"`
	Freight     *decimal.Decimal `json:"freightShare"`
}

type Transfer struct {
	TransferSummary
	Inspection  *string             `json:"inspection"`
	InspectedBy *string             `json:"inspectedBy"`
	Substitute  bool                `json:"substitute"`
	Lines       []TransferLine      `json:"lines"`
	Actions     []string            `json:"actions"`
	Route       *approval.RouteView `json:"route"`
}

func (s *Service) GetTransfer(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondTransfer(w, r, http.StatusOK, id)
}

func (s *Service) respondTransfer(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var t Transfer
	err := s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		list, err := db.List[TransferSummary](ctx, tx, transferSQL+` WHERE t.id = $1 AND t.stock_movement_type = 'CONSUMABLE'`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 || !sees(u, list[0].FromProjectID, list[0].ToProjectID) {
			return httpx.ErrNotFound
		}
		t.TransferSummary = list[0]
		if err := tx.QueryRow(ctx, `
			SELECT i.result, u.display_name FROM inventory.stock_transfer_orders t LEFT JOIN site.inspection_requests i ON i.id = t.condition_inspection_id
			LEFT JOIN iam.users u ON u.id = i.inspected_by WHERE t.id = $1`, id).Scan(&t.Inspection, &t.InspectedBy); err != nil {
			return err
		}
		if t.Lines, err = db.List[TransferLine](ctx, tx, `
			SELECT i.id, i.code, i.name || ' ' || i.spec, i.unit, l.qty, l.received_qty, l.material_value, l.freight_share
			FROM inventory.sto_lines l JOIN inventory.items i ON i.id = l.item_id WHERE l.sto_id = $1 ORDER BY l.line_no`, id); err != nil {
			return err
		}
		if t.Kind != kindHQToSite {
			t.Route, err = approval.LatestRoute(ctx, tx, transferDoc(t.Kind), id, u.ID)
		}
		return err
	})
	if err != nil {
		return err
	}
	if u.HidesCost {
		t.Value, t.Freight = nil, nil
		for i := range t.Lines {
			t.Lines[i].Value, t.Lines[i].Freight = nil, nil
		}
	}
	t.Actions = t.actions(u)
	_, t.Substitute = Receiver(u, t.ToProjectID)
	return httpx.JSON(w, status, t)
}

func transferDoc(kind string) string {
	if kind == kindSiteToHQ {
		return docReturn
	}
	return docSiteToSite
}

func (t *Transfer) actions(u *auth.User) []string {
	out := []string{}
	draft := t.Status == "DRAFT" || t.Status == "RETURNED"
	atSource := t.FromProjectID != nil && u.Scope.Includes(*t.FromProjectID)
	if draft && u.ID == t.CreatorID {
		out = append(out, "EDIT")
		if t.Kind == kindSiteToSite || t.Inspection != nil && *t.Inspection == "PASSED" {
			out = append(out, "SUBMIT")
		}
	}
	if draft && t.Kind == kindSiteToHQ && atSource && u.HasRole("QC_ENGINEER") {
		out = append(out, "INSPECT")
	}
	if (draft || t.Status == "APPROVED") && t.FromProjectID != nil && canCancel(u, *t.FromProjectID, t.CreatorID) {
		out = append(out, "CANCEL")
	}
	if t.Status == "APPROVED" && atSource && u.HasRole(siteStaff...) {
		out = append(out, "SHIP")
	}
	if allowed, _ := Receiver(u, t.ToProjectID); t.Status == "IN_TRANSIT" && allowed && u.ID != t.RequesterID {
		out = append(out, "RECEIVE")
	}
	return out
}

type Destination struct {
	ProjectID   uuid.UUID        `json:"projectId"`
	ProjectCode string           `json:"projectCode"`
	ProjectName string           `json:"projectName"`
	WBS         []DestinationWBS `json:"wbs"`
}

type DestinationWBS struct {
	ID   uuid.UUID `json:"id"`
	Code string    `json:"code"`
	Name string    `json:"name"`
}

// ListDestinations คืนโครงการและ WBS ที่โอนวัสดุไปได้ เฉพาะรหัสและชื่อ เพราะผู้โอนไม่มีสิทธิ์ในโครงการปลายทาง
func (s *Service) ListDestinations(w http.ResponseWriter, r *http.Request) error {
	out := []Destination{}
	err := s.db.InTx(r.Context(), db.SystemScope, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT p.id, p.code, p.name, w.id, w.code, w.name_th FROM project.projects p JOIN cost.project_budgets b ON b.project_id = p.id JOIN project.wbs_codes w ON w.id = b.wbs_id
			WHERE p.status = 'ACTIVE' ORDER BY p.code, p.id, w.code`)
		if err != nil {
			return err
		}
		var d Destination
		var c DestinationWBS
		_, err = pgx.ForEachRow(rows, []any{&d.ProjectID, &d.ProjectCode, &d.ProjectName, &c.ID, &c.Code, &c.Name}, func() error {
			if n := len(out); n == 0 || out[n-1].ProjectID != d.ProjectID {
				out = append(out, d)
			}
			out[len(out)-1].WBS = append(out[len(out)-1].WBS, c)
			return nil
		})
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// ---- เขียนข้อมูล

type lockedTransfer struct {
	ID, From, To           uuid.UUID
	Kind, DocNo, Status    string
	Reason                 string
	MRID                   *uuid.UUID
	FromProject, ToProject *uuid.UUID
	FromWBS, ToWBS         *uuid.UUID
	Creator                uuid.UUID
	Inspection             *string
	Reusable               bool
	Version                int
	Lines                  []stoLine
}

type stoLine struct {
	ID, ItemID uuid.UUID
	Qty        decimal.Decimal
	Value      *decimal.Decimal
	Freight    *decimal.Decimal
	HoldingID  *uuid.UUID
}

func lockTransfer(ctx context.Context, tx pgx.Tx, id uuid.UUID) (*lockedTransfer, error) {
	t := &lockedTransfer{ID: id}
	err := tx.QueryRow(ctx, `
		SELECT t.from_warehouse, t.to_warehouse, t.kind, t.doc_no, t.status, t.reason, t.mr_id, fw.project_id, tw.project_id, t.from_wbs_id, t.to_wbs_id, t.created_by, i.result, t.stock_movement_type = 'REUSABLE', t.version
		FROM inventory.stock_transfer_orders t JOIN inventory.warehouses fw ON fw.id = t.from_warehouse JOIN inventory.warehouses tw ON tw.id = t.to_warehouse
		LEFT JOIN site.inspection_requests i ON i.id = t.condition_inspection_id WHERE t.id = $1 FOR UPDATE OF t`, id).
		Scan(&t.From, &t.To, &t.Kind, &t.DocNo, &t.Status, &t.Reason, &t.MRID, &t.FromProject, &t.ToProject, &t.FromWBS, &t.ToWBS, &t.Creator, &t.Inspection, &t.Reusable, &t.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	t.Lines, err = db.List[stoLine](ctx, tx, `SELECT id, item_id, qty, material_value, freight_share, holding_id FROM inventory.sto_lines WHERE sto_id = $1 ORDER BY line_no`, id)
	return t, err
}

// openTransfer ล็อกใบโอนวัสดุสิ้นเปลืองที่ผู้ใช้มองเห็น และตรวจรุ่นกับสถานะ
func openTransfer(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, version int, statuses ...string) (*lockedTransfer, error) {
	return openMovement(ctx, tx, u, id, false, version, statuses...)
}

func openMovement(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, reusable bool, version int, statuses ...string) (*lockedTransfer, error) {
	t, err := lockTransfer(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if t.Reusable != reusable || !sees(u, t.FromProject, t.ToProject) {
		return nil, httpx.ErrNotFound
	}
	if t.Version != version || !slices.Contains(statuses, t.Status) {
		return nil, httpx.ErrConflict
	}
	return t, nil
}

func (t *lockedTransfer) keys(warehouse uuid.UUID, wbs *uuid.UUID) []Key {
	keys := make([]Key, len(t.Lines))
	for i, l := range t.Lines {
		keys[i] = Key{WarehouseID: warehouse, ItemID: l.ItemID, WBSID: wbs}
	}
	return keys
}

func (s *Service) CreateTransfer(w http.ResponseWriter, r *http.Request) error {
	var in TransferInput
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
	err := s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (id uuid.UUID, err error) {
			if !u.Scope.Includes(in.FromProjectID) {
				return id, httpx.Invalid(map[string]string{"fromProjectId": "ไม่พบโครงการนี้"})
			}
			if err := checkTransfer(ctx, tx, in); err != nil {
				return id, err
			}
			from, err := siteWarehouse(ctx, tx, in.FromProjectID)
			if err != nil {
				return id, err
			}
			to, err := in.target(ctx, tx)
			if err != nil {
				return id, err
			}
			docNo, err := db.NextDocNo(ctx, tx, "STO")
			if err != nil {
				return id, err
			}
			if err := tx.QueryRow(ctx, `
				INSERT INTO inventory.stock_transfer_orders (doc_no, kind, stock_movement_type, from_warehouse, to_warehouse, from_wbs_id, to_wbs_id, reason, created_by)
				VALUES ($1, $2, 'CONSUMABLE', $3, $4, $5, $6, $7, $8) RETURNING id`, docNo, in.Kind, from.ID, to.ID, in.FromWBSID, in.ToWBSID, in.Reason, u.ID).Scan(&id); err != nil {
				return id, err
			}
			if err := saveTransferLines(ctx, tx, id, in.Lines); err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docSTO, id.String(), map[string]any{"doc_no": docNo, "kind": in.Kind, "lines": in.Lines})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondTransfer(w, r, http.StatusCreated, id)
}

func (in TransferInput) target(ctx context.Context, tx pgx.Tx) (Warehouse, error) {
	if in.ToProjectID == nil {
		return centralWarehouse(ctx, tx, "HQ")
	}
	return siteWarehouse(ctx, tx, *in.ToProjectID)
}

func checkTransfer(ctx context.Context, tx pgx.Tx, in TransferInput) error {
	f := valid.Fields{}
	if err := checkConsumable(ctx, tx, f, in.Lines); err != nil {
		return err
	}
	var source bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM cost.project_budgets WHERE project_id = $1 AND wbs_id = $2)`, in.FromProjectID, in.FromWBSID).Scan(&source); err != nil {
		return err
	}
	f.Check(source, "fromWbsId", "ไม่พบ WBS นี้ในโครงการต้นทาง")
	if in.ToProjectID != nil {
		var active, budget bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS (SELECT 1 FROM project.projects WHERE id = $1 AND status = 'ACTIVE'), EXISTS (SELECT 1 FROM cost.project_budgets WHERE project_id = $1 AND wbs_id = $2)`,
			in.ToProjectID, in.ToWBSID).Scan(&active, &budget); err != nil {
			return err
		}
		f.Check(active, "toProjectId", "ไม่พบโครงการนี้หรือโครงการปิดแล้ว")
		f.Check(budget, "toWbsId", "WBS นี้ยังไม่มี Control Budget ในโครงการปลายทาง")
	}
	return f.Err()
}

func saveTransferLines(ctx context.Context, tx pgx.Tx, id uuid.UUID, lines []QtyLine) error {
	if _, err := tx.Exec(ctx, `DELETE FROM inventory.sto_lines WHERE sto_id = $1`, id); err != nil {
		return err
	}
	for i, l := range lines {
		if _, err := tx.Exec(ctx, `INSERT INTO inventory.sto_lines (sto_id, line_no, item_id, qty) VALUES ($1, $2, $3, $4)`, id, i+1, l.ItemID, l.Qty); err != nil {
			return err
		}
	}
	return nil
}

// UpdateTransfer แก้ฉบับร่าง ผลประเมินสภาพเดิมใช้ไม่ได้แล้ว QC ต้องประเมินใหม่
func (s *Service) UpdateTransfer(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in TransferInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		t, err := openTransfer(ctx, tx, u, id, in.Version, "DRAFT", "RETURNED")
		if err != nil {
			return err
		}
		if t.Creator != u.ID {
			return httpx.ErrForbidden
		}
		if t.Kind != in.Kind || *t.FromProject != in.FromProjectID {
			return httpx.Invalid(map[string]string{"fromProjectId": "เปลี่ยนประเภทหรือโครงการต้นทางไม่ได้"})
		}
		if err := checkTransfer(ctx, tx, in); err != nil {
			return err
		}
		to, err := in.target(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE inventory.stock_transfer_orders SET to_warehouse = $2, from_wbs_id = $3, to_wbs_id = $4, reason = $5, status = 'DRAFT', condition_inspection_id = NULL, version = version + 1
			WHERE id = $1`, id, to.ID, in.FromWBSID, in.ToWBSID, in.Reason); err != nil {
			return err
		}
		if err := saveTransferLines(ctx, tx, id, in.Lines); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docSTO, id.String(), map[string]any{"doc_no": t.DocNo, "lines": in.Lines})
	})
	if err != nil {
		return err
	}
	return s.respondTransfer(w, r, http.StatusOK, id)
}

// InspectTransfer บันทึกผลประเมินสภาพของ QC ก่อนส่งใบคืนคลัง HQ เข้าอนุมัติ (FR-3.7 ข้อ 4)
func (s *Service) InspectTransfer(w http.ResponseWriter, r *http.Request) error {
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
	f.Check(in.Passed || in.Note != "", "note", "โปรดระบุเหตุผลที่ไม่ผ่าน")
	f.Check(len([]rune(in.Note)) <= 500, "note", "ข้อความยาวเกิน 500 ตัวอักษร")
	if err := f.Err(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if !u.HasRole("QC_ENGINEER") {
		return httpx.ErrForbidden
	}
	err = s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		t, err := openTransfer(ctx, tx, u, id, in.Version, "DRAFT", "RETURNED")
		if err != nil {
			return err
		}
		if t.Kind != kindSiteToHQ {
			return httpx.ErrConflict
		}
		if t.Creator == u.ID {
			return httpx.NewError(http.StatusForbidden, "SOD_00", "ผู้สร้างใบคืนประเมินสภาพของใบตัวเองไม่ได้")
		}
		inspection, err := site.InspectReturn(ctx, tx, site.PurposeConsumableReturn, t.DocNo, *t.FromProject, t.FromWBS, in.Passed, in.Note, u.ID, t.Creator)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE inventory.stock_transfer_orders SET condition_inspection_id = $2, version = version + 1 WHERE id = $1`, id, inspection); err != nil {
			return err
		}
		title := "QC ประเมินสภาพไม่ผ่าน " + t.DocNo
		if in.Passed {
			title = "QC ประเมินสภาพผ่าน ส่งอนุมัติได้ " + t.DocNo
		}
		if err := notify.User(ctx, tx, t.Creator, "RETURN_INSPECTED", title, "/transfers/"+id.String()); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "INSPECT", docSTO, id.String(), map[string]any{"doc_no": t.DocNo, "passed": in.Passed, "note": in.Note})
	})
	if err != nil {
		return err
	}
	return s.respondTransfer(w, r, http.StatusOK, id)
}

func (t *lockedTransfer) price(ctx context.Context, tx pgx.Tx) ([]decimal.Decimal, decimal.Decimal, error) {
	qty := make([]decimal.Decimal, len(t.Lines))
	for i, l := range t.Lines {
		qty[i] = l.Qty
	}
	return price(ctx, tx, t.keys(t.From, t.FromWBS), qty, "คลังต้นทางมีของพร้อมโอน %s ขาดอีก %s")
}

func (s *Service) SubmitTransfer(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		t, err := openTransfer(ctx, tx, u, id, version, "DRAFT", "RETURNED")
		if err != nil {
			return err
		}
		if t.Creator != u.ID {
			return httpx.ErrForbidden
		}
		if t.Kind == kindSiteToHQ && (t.Inspection == nil || *t.Inspection != "PASSED") {
			return errNotInspected
		}
		total, _, err := t.check(ctx, tx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE inventory.stock_transfer_orders SET status = 'PENDING_APPROVAL', version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{
			DocType: transferDoc(t.Kind), DocID: id, DocNo: t.DocNo, Title: t.Reason, Variant: "ANY", ProjectID: t.FromProject, DestinationID: t.ToProject,
			Amount: total, RoutedAmount: total, CreatedBy: u.ID,
		})
	})
	if err != nil {
		return err
	}
	return s.respondTransfer(w, r, http.StatusOK, id)
}

// check ตรวจของต้นทางและงบปลายทาง TOA #28 ไม่มีเส้นทางเกินงบ จึงบล็อกเมื่องบปลายทางไม่พอ
func (t *lockedTransfer) check(ctx context.Context, tx pgx.Tx) (total decimal.Decimal, values []decimal.Decimal, err error) {
	var budget cost.Budget
	if t.Kind == kindSiteToSite {
		if budget, err = cost.Lock(ctx, tx, *t.ToProject, *t.ToWBS); err != nil {
			return total, nil, err
		}
	}
	if err := lockKeys(ctx, tx, false, t.keys(t.From, t.FromWBS)); err != nil {
		return total, nil, err
	}
	if values, total, err = t.price(ctx, tx); err != nil {
		return total, nil, err
	}
	if t.Kind == kindSiteToSite && total.GreaterThan(budget.Remaining()) {
		return total, nil, httpx.NewError(http.StatusUnprocessableEntity, "OVER_BUDGET", "งบคงเหลือของ WBS ปลายทางไม่พอรับวัสดุนี้")
	}
	return total, values, nil
}

// onTransferDecided จองของต้นทาง และบันทึก Committed ของโครงการปลายทางเมื่อเป็นการโอนข้ามไซต์ (FR-3.7 ข้อ 5)
func (s *Service) onTransferDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, actor uuid.UUID) error {
	t, err := lockTransfer(ctx, tx, id)
	if err != nil {
		return err
	}
	if outcome == approval.Approved {
		total, values, err := t.check(ctx, tx)
		if isInvalid(err) {
			return errStockShort
		}
		if err != nil {
			return err
		}
		for i, k := range t.keys(t.From, t.FromWBS) {
			committed := decimal.Zero
			if t.Kind == kindSiteToSite {
				committed = values[i]
			}
			if err := addReservation(ctx, tx, "sto_line_id", t.Lines[i].ID, k, t.Lines[i].Qty, values[i], committed); err != nil {
				return err
			}
		}
		if t.Kind == kindSiteToSite {
			if err := postToday(ctx, tx, cost.Entry{ProjectID: *t.ToProject, WBSID: *t.ToWBS, Event: "RESERVE", SourceType: docSTO, SourceID: id, Committed: total, By: actor}); err != nil {
				return err
			}
		}
	}
	return t.setStatus(ctx, tx, outcome)
}

func (t *lockedTransfer) setStatus(ctx context.Context, tx pgx.Tx, status string) error {
	_, err := tx.Exec(ctx, `UPDATE inventory.stock_transfer_orders SET status = $2, version = version + 1 WHERE id = $1`, t.ID, status)
	return err
}

func (t *lockedTransfer) release(ctx context.Context, tx pgx.Tx, status string, by uuid.UUID) error {
	if t.Status == "APPROVED" {
		if t.Kind == kindSiteToSite {
			if _, err := cost.Lock(ctx, tx, *t.ToProject, *t.ToWBS); err != nil {
				return err
			}
		}
		committed, err := closeReservations(ctx, tx, ofSTO, t.ID, "RELEASED")
		if err != nil {
			return err
		}
		if t.Kind == kindSiteToSite {
			if err := postToday(ctx, tx, cost.Entry{ProjectID: *t.ToProject, WBSID: *t.ToWBS, Event: "RELEASE", SourceType: docSTO, SourceID: t.ID, Committed: committed.Neg(), By: by}); err != nil {
				return err
			}
		}
	}
	return t.setStatus(ctx, tx, status)
}

func (s *Service) CancelTransfer(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		t, err := openTransfer(ctx, tx, u, id, version, "DRAFT", "RETURNED", "APPROVED")
		if err != nil {
			return err
		}
		if t.FromProject == nil || !canCancel(u, *t.FromProject, t.Creator) {
			return httpx.ErrForbidden
		}
		if err := t.release(ctx, tx, "CANCELLED", u.ID); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "CANCEL", docSTO, id.String(), map[string]any{"doc_no": t.DocNo, "from": t.Status})
	})
	if err != nil {
		return err
	}
	return s.respondTransfer(w, r, http.StatusOK, id)
}

func (t *lockedTransfer) link() string {
	if t.Reusable {
		return "/equipment/transfers/" + t.ID.String()
	}
	return "/transfers/" + t.ID.String()
}

func expireTransfer(ctx context.Context, tx pgx.Tx, id uuid.UUID) error {
	t, err := lockTransfer(ctx, tx, id)
	if err != nil || t.Status != "APPROVED" {
		return err
	}
	if err := t.release(ctx, tx, "AUTO_RELEASED", audit.SystemUser); err != nil {
		return err
	}
	if err := notify.User(ctx, tx, t.Creator, "STO_AUTO_RELEASED", "ใบโอนหมดเวลาจองและถูกปล่อยของคืน "+t.DocNo, t.link()); err != nil {
		return err
	}
	return audit.Write(ctx, tx, audit.SystemUser, "AUTO_RELEASE", docSTO, id.String(), map[string]any{"doc_no": t.DocNo})
}

func (s *Service) ShipTransfer(w http.ResponseWriter, r *http.Request) error {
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
	err = s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		t, err := openTransfer(ctx, tx, u, id, in.Version, "APPROVED")
		if err != nil {
			return err
		}
		if t.FromProject == nil || !u.HasRole(siteStaff...) || !u.Scope.Includes(*t.FromProject) {
			return httpx.ErrForbidden
		}
		if t.Kind == kindSiteToHQ && !in.Freight.IsZero() {
			// ค่าขนส่งขากลับเป็นค่าใช้จ่าย ไม่ใช่ต้นทุนของวัสดุที่คืน
			return httpx.Invalid(map[string]string{"freight": "ใบคืนคลัง HQ ไม่ปันค่าขนส่งเข้าวัสดุ"})
		}
		if err := t.ship(ctx, tx, u, in); err != nil {
			return err
		}
		if _, err := closeReservations(ctx, tx, ofSTO, id, "SHIPPED"); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "SHIP", docSTO, id.String(), map[string]any{"doc_no": t.DocNo, "freight": in.Freight})
	})
	if err != nil {
		return err
	}
	return s.respondTransfer(w, r, http.StatusOK, id)
}

// ship ย้ายของที่จองไว้จากต้นทางไปคลังระหว่างทาง มูลค่าเท่ากับต้นทุนเฉลี่ยขณะส่งบวกค่าขนส่งที่ปันตามมูลค่า (FR-3.7 ข้อ 2)
// ต้นทางที่เป็นไซต์ลด Uninstalled ทันที
func (t *lockedTransfer) ship(ctx context.Context, tx pgx.Tx, u *auth.User, in ShipInput) error {
	doc, err := in.doc(ctx, tx, t.ID, u.ID)
	if err != nil {
		return err
	}
	transit, err := centralWarehouse(ctx, tx, "IN_TRANSIT")
	if err != nil {
		return err
	}
	if t.FromProject != nil {
		if _, err := cost.Lock(ctx, tx, *t.FromProject, *t.FromWBS); err != nil {
			return err
		}
	}
	source, moving := t.keys(t.From, t.FromWBS), t.keys(transit.ID, nil)
	if err := Lock(ctx, tx, append(slices.Clone(source), moving...)...); err != nil {
		return err
	}
	values, total := make([]decimal.Decimal, len(t.Lines)), decimal.Zero
	for i, l := range t.Lines {
		if values[i], err = takeReserved(ctx, tx, source[i], "SHIP_OUT", l.Qty, doc); err != nil {
			return err
		}
		total = total.Add(values[i])
	}
	freight := allocate(in.Freight, values, total)
	for i, l := range t.Lines {
		if err := Receive(ctx, tx, moving[i], "TRANSIT_IN", l.Qty, values[i].Add(freight[i]), doc); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE inventory.sto_lines SET material_value = $2, freight_share = $3 WHERE id = $1`, l.ID, values[i], freight[i]); err != nil {
			return err
		}
	}
	if t.FromProject != nil {
		if _, err := cost.Post(ctx, tx, cost.Entry{ProjectID: *t.FromProject, WBSID: *t.FromWBS, Event: "SHIP", SourceType: docSTO, SourceID: t.ID, Uninstalled: total.Neg(),
			DocumentDate: doc.DocumentDate, PostingDate: doc.PostingDate, By: u.ID}); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `
		UPDATE inventory.stock_transfer_orders SET status = 'IN_TRANSIT', freight_amount = $2, shipped_by = $3, shipped_at = now(), version = version + 1 WHERE id = $1`, t.ID, in.Freight, u.ID)
	return err
}

// allocate ปันค่าขนส่งตามมูลค่า บรรทัดสุดท้ายรับเศษปัด ผลรวมจึงเท่ากับยอดเดิมเสมอ
func allocate(freight decimal.Decimal, values []decimal.Decimal, total decimal.Decimal) []decimal.Decimal {
	out, left, base := make([]decimal.Decimal, len(values)), freight, total
	for i, v := range values {
		if i == len(values)-1 || base.IsZero() {
			out[len(values)-1] = left
			break
		}
		out[i] = left.Mul(v).Div(base).Round(2)
		left, base = left.Sub(out[i]), base.Sub(v)
	}
	return out
}

type ReceiveInput struct {
	DocumentDate     string    `json:"documentDate"`
	SubstituteReason string    `json:"substituteReason"`
	Lines            []QtyLine `json:"lines"`
	Version          int       `json:"version"`
}

// ReceiveTransfer รับของปลายทาง ปล่อย Committed ทั้งก้อน บันทึกเฉพาะของที่ได้รับ ส่วนที่ขาดค้างในคลังระหว่างทางเข้า Discrepancy Queue (FR-3.7 ข้อ 3)
func (s *Service) ReceiveTransfer(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in ReceiveInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	f := valid.Fields{}
	f.Check(valid.Date(in.DocumentDate) && in.DocumentDate <= db.Today(), "documentDate", "ต้องเป็นวันที่ไม่เกินวันนี้")
	for i, l := range in.Lines {
		f.Check(valid.Decimal(l.Qty, 4), fmt.Sprintf("lines.%d.qty", i), "จำนวนต้องไม่ติดลบและมีทศนิยมไม่เกิน 4 ตำแหน่ง")
	}
	if err := f.Err(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error { return receiveTransfer(ctx, tx, u, id, in) })
	if err != nil {
		return err
	}
	return s.respondTransfer(w, r, http.StatusOK, id)
}

func receiveTransfer(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, in ReceiveInput) error {
	// ล็อกใบเบิกก่อนใบโอนเสมอ
	var mrID *uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT mr_id FROM inventory.stock_transfer_orders WHERE id = $1`, id).Scan(&mrID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	var m *lockedMR
	var err error
	if mrID != nil {
		if m, err = lockMR(ctx, tx, *mrID); err != nil {
			return err
		}
	}
	t, err := openTransfer(ctx, tx, u, id, in.Version, "IN_TRANSIT")
	if err != nil {
		return err
	}
	requester := t.Creator
	if m != nil {
		requester = m.Creator
	}
	substitute, err := CheckReceiver(u, t.ToProject, requester, in.SubstituteReason)
	if err != nil {
		return err
	}
	received, err := matchReceived(t.Lines, in.Lines)
	if err != nil {
		return err
	}
	posting, err := finance.PostingDate(ctx, tx, in.DocumentDate)
	if err != nil {
		return err
	}
	doc := Doc{Type: docSTO, ID: id, DocumentDate: in.DocumentDate, PostingDate: posting, By: u.ID}
	transit, err := centralWarehouse(ctx, tx, "IN_TRANSIT")
	if err != nil {
		return err
	}
	if t.ToProject != nil {
		if _, err := cost.Lock(ctx, tx, *t.ToProject, *t.ToWBS); err != nil {
			return err
		}
	}
	moving, target := t.keys(transit.ID, nil), t.keys(t.To, t.ToWBS)
	if err := Lock(ctx, tx, append(slices.Clone(moving), target...)...); err != nil {
		return err
	}
	arrived, missing := decimal.Zero, false
	for i, l := range t.Lines {
		res, err := ReceiveTransfer(l.Qty, received[i], decimal.Zero, *l.Value, *l.Freight)
		if err != nil {
			return err
		}
		if err := takeExact(ctx, tx, moving[i], "TRANSIT_OUT", received[i], res.ToUninstalled, doc); err != nil {
			return err
		}
		if err := Receive(ctx, tx, target[i], "TRANSFER_RECEIPT", received[i], res.ToUninstalled, doc); err != nil {
			return err
		}
		arrived = arrived.Add(res.ToUninstalled)
		if _, err := tx.Exec(ctx, `UPDATE inventory.sto_lines SET received_qty = $2, received_value = $3 WHERE id = $1`, l.ID, received[i], res.ToUninstalled); err != nil {
			return err
		}
		if short := l.Qty.Sub(received[i]); short.Sign() > 0 {
			missing = true
			if _, err := tx.Exec(ctx, `INSERT INTO inventory.transfer_discrepancies (sto_line_id, missing_qty, value) VALUES ($1, $2, $3)`, l.ID, short, res.Discrepancy); err != nil {
				return err
			}
		}
	}
	status := "RECEIVED"
	if missing {
		status = "DISCREPANCY_ON_HOLD"
		if err := notify.Role(ctx, tx, "WAREHOUSE_OFFICER", "TRANSFER_SHORT", "ปลายทางรับของไม่ครบ "+t.DocNo, "/transfers/"+id.String()); err != nil {
			return err
		}
	}
	if t.ToProject != nil {
		if err := postArrival(ctx, tx, t, m, arrived, doc); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `
		UPDATE inventory.stock_transfer_orders SET status = $2, received_by = $3, received_at = now(), version = version + 1 WHERE id = $1`, id, status, u.ID); err != nil {
		return err
	}
	if m != nil {
		if err := m.setStatus(ctx, tx, status); err != nil {
			return err
		}
	}
	if substitute {
		if err := LogSubstitute(ctx, tx, docSTO, id, t.DocNo, t.ToProject, in.SubstituteReason, u.ID); err != nil {
			return err
		}
	}
	return audit.Write(ctx, tx, u.ID, "RECEIVE", docSTO, id.String(), map[string]any{"doc_no": t.DocNo, "lines": in.Lines, "status": status})
}

func matchReceived(lines []stoLine, in []QtyLine) ([]decimal.Decimal, error) {
	f := valid.Fields{}
	f.Check(len(in) == len(lines), "lines", "ต้องระบุจำนวนที่รับให้ครบทุกรายการ")
	received := make([]decimal.Decimal, len(lines))
	for i, l := range lines {
		at := slices.IndexFunc(in, func(x QtyLine) bool { return x.ItemID == l.ItemID })
		if at < 0 {
			f.Check(false, "lines", "ต้องระบุจำนวนที่รับให้ครบทุกรายการ")
			continue
		}
		received[i] = in[at].Qty
		f.Check(received[i].LessThanOrEqual(l.Qty), fmt.Sprintf("lines.%d.qty", at), "รับได้ไม่เกินที่ส่งมา "+l.Qty.String())
	}
	return received, f.Err()
}

// postArrival ย้ายยอดของโครงการปลายทางจาก Committed ไป Uninstalled ถ้าค่าขนส่งทำให้เกินงบ ให้รับของได้แต่บันทึกเป็นรายการต้องตรวจ
func postArrival(ctx context.Context, tx pgx.Tx, t *lockedTransfer, m *lockedMR, arrived decimal.Decimal, doc Doc) error {
	where, source := ofSTO, t.ID
	if m != nil {
		where, source = ofMR, m.ID
	}
	var committed decimal.Decimal
	if err := tx.QueryRow(ctx, `SELECT coalesce(sum(r.committed_amount), 0) FROM inventory.stock_reservations r WHERE r.status = 'SHIPPED' AND `+where, source).Scan(&committed); err != nil {
		return err
	}
	remaining, err := cost.Post(ctx, tx, cost.Entry{ProjectID: *t.ToProject, WBSID: *t.ToWBS, Event: "RECEIPT", SourceType: docSTO, SourceID: t.ID,
		Committed: committed.Neg(), Uninstalled: arrived, DocumentDate: doc.DocumentDate, PostingDate: doc.PostingDate, By: doc.By})
	if err != nil {
		return err
	}
	if remaining.Sign() >= 0 || arrived.LessThanOrEqual(committed) {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO core.control_exceptions (exception_type, doc_type, doc_id, project_id, reviewer_role, detail, raised_by)
		VALUES ('FREIGHT_OVER_BUDGET', $1, $2, $3, 'COST_CONTROL_MANAGER', $4, $5)`, docSTO, t.ID, t.ToProject,
		map[string]any{"doc_no": t.DocNo, "over": remaining.Neg()}, doc.By); err != nil {
		return err
	}
	title, link := "ค่าขนส่งทำให้ WBS เกินงบ "+t.DocNo, "/transfers/"+t.ID.String()
	if err := notify.Role(ctx, tx, "COST_CONTROL_MANAGER", "FREIGHT_OVER_BUDGET", title, link); err != nil {
		return err
	}
	return notify.ProjectPM(ctx, tx, *t.ToProject, "FREIGHT_OVER_BUDGET", title, link)
}

// ---- ของระหว่างทาง

type InTransit struct {
	TransferID uuid.UUID        `json:"transferId"`
	DocNo      string           `json:"docNo"`
	FromName   string           `json:"fromName"`
	ToName     string           `json:"toName"`
	ItemCode   string           `json:"itemCode"`
	ItemName   string           `json:"itemName"`
	Unit       string           `json:"unit"`
	Qty        decimal.Decimal  `json:"qty"`
	Value      *decimal.Decimal `json:"value"`
	ShippedOn  string           `json:"shippedOn"`
	Reusable   bool             `json:"reusable"`
}

// ListInTransit คือของที่อยู่ระหว่างทาง ณ สิ้นวันที่กำหนด ตามวันที่ลงบัญชี ใช้ตรวจ Cut-off ตอนปิดงวด (FR-3.7 ข้อ 2)
func (s *Service) ListInTransit(w http.ResponseWriter, r *http.Request) error {
	asOf := r.URL.Query().Get("asOf")
	if asOf == "" {
		asOf = db.Today()
	}
	if !valid.Date(asOf) {
		return httpx.Invalid(map[string]string{"asOf": "วันที่ไม่ถูกต้อง"})
	}
	u := auth.Current(r.Context())
	var out []InTransit
	err := s.db.InTx(r.Context(), db.SystemScope, func(tx pgx.Tx) (err error) {
		out, err = db.List[InTransit](r.Context(), tx, `
			SELECT t.id, t.doc_no, fw.name || coalesce(' ' || fp.name, ''), tw.name || coalesce(' ' || tp.name, ''), i.code, i.name || ' ' || i.spec, i.unit, x.qty, x.value, x.shipped, t.stock_movement_type = 'REUSABLE'
			FROM (SELECT coalesce(l.sto_id, v.source_id) AS sto_id, v.item_id, sum(v.qty) AS qty, sum(v.value) AS value, (min(v.document_date) FILTER (WHERE v.qty > 0))::text AS shipped
			      FROM inventory.stock_movements v JOIN inventory.warehouses w ON w.id = v.warehouse_id AND w.kind = 'IN_TRANSIT'
			      LEFT JOIN inventory.transfer_discrepancies d ON v.source_type = 'WRITE_OFF' AND d.adjustment_id = v.source_id LEFT JOIN inventory.sto_lines l ON l.id = d.sto_line_id
			      WHERE v.posting_date <= $1 GROUP BY 1, 2 HAVING sum(v.qty) <> 0) x
			JOIN inventory.stock_transfer_orders t ON t.id = x.sto_id JOIN inventory.items i ON i.id = x.item_id
			JOIN inventory.warehouses fw ON fw.id = t.from_warehouse JOIN inventory.warehouses tw ON tw.id = t.to_warehouse
			LEFT JOIN project.projects fp ON fp.id = fw.project_id LEFT JOIN project.projects tp ON tp.id = tw.project_id
			WHERE $2 OR fw.project_id = ANY ($3) OR tw.project_id = ANY ($3) ORDER BY x.shipped, t.doc_no, i.code`, asOf, u.Scope.AllProjects, u.Scope.ProjectIDs)
		return err
	})
	if err != nil {
		return err
	}
	if u.HidesCost {
		for i := range out {
			out[i].Value = nil
		}
	}
	return httpx.JSON(w, http.StatusOK, out)
}

type Discrepancy struct {
	ID           uuid.UUID        `json:"id"`
	TransferID   uuid.UUID        `json:"transferId"`
	DocNo        string           `json:"docNo"`
	FromName     string           `json:"fromName"`
	ToName       string           `json:"toName"`
	ItemCode     string           `json:"itemCode"`
	ItemName     string           `json:"itemName"`
	Unit         string           `json:"unit"`
	MissingQty   decimal.Decimal  `json:"missingQty"`
	Value        *decimal.Decimal `json:"value"`
	AdjustmentID *uuid.UUID       `json:"adjustmentId"`
	ResolvedAt   *time.Time       `json:"resolvedAt"`
	Reusable     bool             `json:"reusable"`
}

// ListDiscrepancies คือคิวของขาดระหว่างส่ง ต้นทุนอยู่ที่คลัง HQ จึงแสดงกับผู้ใช้ที่เห็นทุกโครงการเท่านั้น
func (s *Service) ListDiscrepancies(w http.ResponseWriter, r *http.Request) error {
	u := auth.Current(r.Context())
	if !u.Scope.AllProjects {
		return httpx.ErrForbidden
	}
	var out []Discrepancy
	err := s.db.InTx(r.Context(), db.SystemScope, func(tx pgx.Tx) (err error) {
		out, err = db.List[Discrepancy](r.Context(), tx, `
			SELECT d.id, t.id, t.doc_no, fw.name || coalesce(' ' || fp.name, ''), tw.name || coalesce(' ' || tp.name, ''), i.code, i.name || ' ' || i.spec, i.unit, d.missing_qty, d.value, d.adjustment_id, d.resolved_at, t.stock_movement_type = 'REUSABLE'
			FROM inventory.transfer_discrepancies d JOIN inventory.sto_lines l ON l.id = d.sto_line_id JOIN inventory.stock_transfer_orders t ON t.id = l.sto_id JOIN inventory.items i ON i.id = l.item_id
			JOIN inventory.warehouses fw ON fw.id = t.from_warehouse JOIN inventory.warehouses tw ON tw.id = t.to_warehouse
			LEFT JOIN project.projects fp ON fp.id = fw.project_id LEFT JOIN project.projects tp ON tp.id = tw.project_id
			ORDER BY d.resolved_at IS NOT NULL, t.received_at DESC, i.code LIMIT 300`)
		return err
	})
	if err != nil {
		return err
	}
	if u.HidesCost {
		for i := range out {
			out[i].Value = nil
		}
	}
	return httpx.JSON(w, http.StatusOK, out)
}
