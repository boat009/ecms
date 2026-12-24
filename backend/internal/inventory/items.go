package inventory

import (
	"context"
	"errors"
	"net/http"
	"regexp"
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

const docItem = "ITEM"

type Service struct {
	db        *db.DB
	approvals *approval.Service
}

func NewService(d *db.DB, a *approval.Service) *Service {
	s := &Service{db: d, approvals: a}
	a.Handle(docItem, s.onItemDecided)
	a.Handle(docMR, s.onMRDecided)
	a.Handle(docSiteToSite, s.onTransferDecided)
	a.Handle(docReturn, s.onTransferDecided)
	a.Handle(docWriteOff, s.onAdjustmentDecided)
	a.Handle(docWriteDown, s.onAdjustmentDecided)
	a.Handle(docEquipment, s.onEquipmentDecided)
	a.Handle(docRentalRate, s.onRentalRateDecided)
	a.Handle(docEquipmentLoss, s.onLossDecided)
	return s
}

type Item struct {
	ID             uuid.UUID        `json:"id"`
	Code           string           `json:"code"`
	Name           string           `json:"name"`
	Spec           string           `json:"spec"`
	Unit           string           `json:"unit"`
	ItemType       string           `json:"itemType"`
	ReferencePrice *decimal.Decimal `json:"referencePrice"`
	Status         string           `json:"status"`
	ChangeStatus   *string          `json:"changeStatus"`
}

const itemSQL = `
	SELECT i.id, i.code, i.name, i.spec, i.unit, i.item_type, i.reference_price, i.status,
	  (SELECT r.status FROM inventory.item_revisions r WHERE r.item_id = i.id AND r.status IN ('DRAFT','PENDING_APPROVAL','RETURNED') AND i.status IN ('ACTIVE','INACTIVE'))
	FROM inventory.items i`

// ListItems คืนรหัสที่เปิดใช้งาน หรือทุกสถานะเมื่อส่ง all=true ราคาอ้างอิงซ่อนจากผู้ใช้หน้างาน (SRS 2.2)
func (s *Service) ListItems(w http.ResponseWriter, r *http.Request) error {
	where := ` WHERE i.status = 'ACTIVE'`
	if r.URL.Query().Get("all") == "true" {
		where = ""
	}
	var items []Item
	err := s.db.InTx(r.Context(), db.Scope{}, func(tx pgx.Tx) (err error) {
		items, err = db.List[Item](r.Context(), tx, itemSQL+where+` ORDER BY i.code`)
		return err
	})
	if err != nil {
		return err
	}
	if auth.Current(r.Context()).HidesCost {
		for i := range items {
			items[i].ReferencePrice = nil
		}
	}
	return httpx.JSON(w, http.StatusOK, items)
}

type ItemRevision struct {
	Revision        int              `json:"revision"`
	Name            string           `json:"name"`
	Spec            string           `json:"spec"`
	Unit            string           `json:"unit"`
	ItemType        string           `json:"itemType"`
	ReferencePrice  *decimal.Decimal `json:"referencePrice"`
	QtyTolerancePct decimal.Decimal  `json:"qtyTolerancePct"`
	IsActive        bool             `json:"isActive"`
	Reason          string           `json:"reason"`
	Status          string           `json:"status"`
	CreatedBy       string           `json:"createdBy"`
	CreatorID       uuid.UUID        `json:"-"`
	CreatedAt       time.Time        `json:"createdAt"`
}

type ItemDetail struct {
	Item
	QtyTolerancePct decimal.Decimal     `json:"qtyTolerancePct"`
	Version         int                 `json:"version"`
	CanEdit         bool                `json:"canEdit"`
	CanSubmit       bool                `json:"canSubmit"`
	Revisions       []ItemRevision      `json:"revisions"`
	Route           *approval.RouteView `json:"route"`
}

func (s *Service) GetItem(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondItem(w, r, http.StatusOK, id)
}

func (s *Service) respondItem(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	d := &ItemDetail{}
	err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) error {
		items, err := db.List[Item](ctx, tx, itemSQL+` WHERE i.id = $1`, id)
		if err != nil {
			return err
		}
		if len(items) == 0 {
			return httpx.ErrNotFound
		}
		d.Item = items[0]
		if err := tx.QueryRow(ctx, `SELECT qty_tolerance_pct, version FROM inventory.items WHERE id = $1`, id).Scan(&d.QtyTolerancePct, &d.Version); err != nil {
			return err
		}
		if d.Revisions, err = db.List[ItemRevision](ctx, tx, `
			SELECT r.revision, r.name, r.spec, r.unit, r.item_type, r.reference_price, r.qty_tolerance_pct, r.is_active, r.reason, r.status, u.display_name, r.created_by, r.created_at
			FROM inventory.item_revisions r JOIN iam.users u ON u.id = r.created_by WHERE r.item_id = $1 ORDER BY r.revision DESC`, id); err != nil {
			return err
		}
		d.Route, err = approval.LatestRoute(ctx, tx, docItem, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	open := len(d.Revisions) > 0 && isOpen(d.Revisions[0].Status)
	d.CanSubmit = open && editable(d.Revisions[0].Status) && d.Revisions[0].CreatorID == u.ID
	d.CanEdit = u.Can("item", "UPDATE") && (d.CanSubmit || !open)
	if u.HidesCost {
		d.ReferencePrice = nil
		for i := range d.Revisions {
			d.Revisions[i].ReferencePrice = nil
		}
	}
	return httpx.JSON(w, status, d)
}

func editable(status string) bool { return status == "DRAFT" || status == "RETURNED" }
func isOpen(status string) bool   { return editable(status) || status == "PENDING_APPROVAL" }

type ItemInput struct {
	Code            string           `json:"code"`
	Name            string           `json:"name"`
	Spec            string           `json:"spec"`
	Unit            string           `json:"unit"`
	ItemType        string           `json:"itemType"`
	ReferencePrice  *decimal.Decimal `json:"referencePrice"`
	QtyTolerancePct decimal.Decimal  `json:"qtyTolerancePct"`
	IsActive        bool             `json:"isActive"`
	Reason          string           `json:"reason"`
	Version         int              `json:"version"`
}

var itemCode = regexp.MustCompile(`^[A-Z0-9][A-Z0-9-]{1,29}$`)

func (in *ItemInput) validate() error {
	f := valid.Fields{}
	in.Code = strings.ToUpper(strings.TrimSpace(in.Code))
	f.Check(itemCode.MatchString(in.Code), "code", "ใช้ A-Z, 0-9 และ - ความยาว 2 ถึง 30 ตัวอักษร")
	f.Text(&in.Name, "name", "โปรดระบุชื่อสินค้า")
	in.Spec = strings.TrimSpace(in.Spec)
	f.Check(len(in.Spec) <= 1500, "spec", "สเปกยาวเกินไป")
	f.Text(&in.Unit, "unit", "โปรดระบุหน่วยนับ")
	f.Check(in.ItemType == "CONSUMABLE" || in.ItemType == "REUSABLE", "itemType", "โปรดเลือกประเภท")
	f.Check(in.ReferencePrice == nil || valid.Decimal(*in.ReferencePrice, 6), "referencePrice", "ราคาต้องไม่ติดลบ และมีทศนิยมไม่เกิน 6 ตำแหน่ง")
	f.Check(valid.Decimal(in.QtyTolerancePct, 2) && in.QtyTolerancePct.LessThanOrEqual(decimal.NewFromInt(100)), "qtyTolerancePct", "ต้องอยู่ระหว่าง 0 ถึง 100")
	in.Reason = strings.TrimSpace(in.Reason)
	return f.Err()
}

func (s *Service) CreateItem(w http.ResponseWriter, r *http.Request) error {
	var in ItemInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	in.IsActive = true
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var id uuid.UUID
	err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (id uuid.UUID, err error) {
			if err := noDuplicate(ctx, tx, uuid.Nil, in.Name, in.Spec, in.Unit); err != nil {
				return id, err
			}
			err = tx.QueryRow(ctx, `
				INSERT INTO inventory.items (code, name, spec, unit, item_type, reference_price, qty_tolerance_pct, created_by)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
				in.Code, in.Name, in.Spec, in.Unit, in.ItemType, in.ReferencePrice, in.QtyTolerancePct, u.ID).Scan(&id)
			if db.Violates(err, "items_code_key") {
				return id, httpx.Invalid(map[string]string{"code": "รหัสนี้มีอยู่แล้ว"})
			}
			if err != nil {
				return id, err
			}
			if err := insertRevision(ctx, tx, id, u.ID, in); err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docItem, id.String(), map[string]any{"code": in.Code, "name": in.Name})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondItem(w, r, http.StatusCreated, id)
}

func insertRevision(ctx context.Context, tx pgx.Tx, id, user uuid.UUID, in ItemInput) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO inventory.item_revisions (item_id, revision, name, spec, unit, item_type, reference_price, qty_tolerance_pct, is_active, reason, created_by)
		SELECT $1, coalesce(max(revision), 0) + 1, $2, $3, $4, $5, $6, $7, $8, $9, $10 FROM inventory.item_revisions WHERE item_id = $1`,
		id, in.Name, in.Spec, in.Unit, in.ItemType, in.ReferencePrice, in.QtyTolerancePct, in.IsActive, in.Reason, user)
	return err
}

// noDuplicate เทียบชื่อ สเปก และหน่วย โดยไม่สนช่องว่างและตัวพิมพ์ ใช้นิพจน์เดียวกับ index items_no_duplicate
func noDuplicate(ctx context.Context, tx pgx.Tx, self uuid.UUID, name, spec, unit string) error {
	var code string
	err := tx.QueryRow(ctx, `
		SELECT code FROM inventory.items
		WHERE status IN ('PENDING_APPROVAL','ACTIVE') AND id <> $1 AND lower(unit) = lower($4)
		  AND lower(regexp_replace(name || ' ' || spec, '\s+', '', 'g')) = lower(regexp_replace($2::text || ' ' || $3::text, '\s+', '', 'g')) LIMIT 1`,
		self, name, spec, unit).Scan(&code)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return httpx.Invalid(map[string]string{"name": "ชื่อ สเปก และหน่วยซ้ำกับรหัส " + code})
}

type lockedItem struct {
	Code, Name, Spec, Unit, Type, Status string
	RevisionID                           *uuid.UUID
	Creator                              *uuid.UUID
}

func (i lockedItem) approvedBefore() bool { return i.Status == "ACTIVE" || i.Status == "INACTIVE" }

// lockItem ล็อกรหัสสินค้าพร้อมคำขอที่ยังแก้ได้ของผู้ใช้
func lockItem(ctx context.Context, tx pgx.Tx, id, user uuid.UUID, version int) (lockedItem, error) {
	var it lockedItem
	var current int
	err := tx.QueryRow(ctx, `SELECT code, name, spec, unit, item_type, status, version FROM inventory.items WHERE id = $1 FOR UPDATE`, id).
		Scan(&it.Code, &it.Name, &it.Spec, &it.Unit, &it.Type, &it.Status, &current)
	if errors.Is(err, pgx.ErrNoRows) {
		return it, httpx.ErrNotFound
	}
	if err != nil {
		return it, err
	}
	var status *string
	err = tx.QueryRow(ctx, `SELECT id, created_by, status FROM inventory.item_revisions WHERE item_id = $1 AND status IN ('DRAFT','PENDING_APPROVAL','RETURNED')`, id).
		Scan(&it.RevisionID, &it.Creator, &status)
	switch {
	case err != nil && !errors.Is(err, pgx.ErrNoRows):
		return it, err
	case it.Creator != nil && *it.Creator != user:
		return it, httpx.ErrForbidden
	case current != version || status != nil && !editable(*status):
		return it, httpx.ErrConflict
	}
	return it, nil
}

// UpdateItem บันทึกคำขอแก้ไข รหัสที่ใช้งานอยู่ยังใช้ค่าเดิมจนกว่าจะอนุมัติ
func (s *Service) UpdateItem(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in ItemInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) error {
		it, err := lockItem(ctx, tx, id, u.ID, in.Version)
		if err != nil {
			return err
		}
		f := valid.Fields{}
		f.Check(in.Code == it.Code, "code", "เปลี่ยนรหัสไม่ได้")
		if it.approvedBefore() {
			f.Check(in.Unit == it.Unit, "unit", "เปลี่ยนหน่วยของรหัสที่เคยใช้งานแล้วไม่ได้ โปรดสร้างรหัสใหม่")
			f.Check(in.ItemType == it.Type, "itemType", "เปลี่ยนประเภทของรหัสที่เคยใช้งานแล้วไม่ได้ โปรดสร้างรหัสใหม่")
			f.Check(in.Reason != "", "reason", "โปรดระบุเหตุผลที่แก้ไข")
		} else {
			in.IsActive = true
		}
		if err := f.Err(); err != nil {
			return err
		}
		if in.IsActive {
			if err := noDuplicate(ctx, tx, id, in.Name, in.Spec, in.Unit); err != nil {
				return err
			}
		}
		if it.RevisionID == nil {
			err = insertRevision(ctx, tx, id, u.ID, in)
		} else {
			_, err = tx.Exec(ctx, `
				UPDATE inventory.item_revisions SET name = $2, spec = $3, unit = $4, item_type = $5, reference_price = $6, qty_tolerance_pct = $7, is_active = $8, reason = $9 WHERE id = $1`,
				it.RevisionID, in.Name, in.Spec, in.Unit, in.ItemType, in.ReferencePrice, in.QtyTolerancePct, in.IsActive, in.Reason)
		}
		if err != nil {
			return err
		}
		if it.approvedBefore() {
			_, err = tx.Exec(ctx, `UPDATE inventory.items SET version = version + 1 WHERE id = $1`, id)
		} else {
			_, err = tx.Exec(ctx, `
				UPDATE inventory.items SET name = $2, spec = $3, unit = $4, item_type = $5, reference_price = $6, qty_tolerance_pct = $7,
				  status = CASE status WHEN 'REJECTED' THEN 'DRAFT' ELSE status END, version = version + 1 WHERE id = $1`,
				id, in.Name, in.Spec, in.Unit, in.ItemType, in.ReferencePrice, in.QtyTolerancePct)
		}
		if err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docItem, id.String(), map[string]any{
			"name": in.Name, "spec": in.Spec, "reference_price": in.ReferencePrice, "qty_tolerance_pct": in.QtyTolerancePct, "is_active": in.IsActive, "reason": in.Reason})
	})
	if err != nil {
		return err
	}
	return s.respondItem(w, r, http.StatusOK, id)
}

func (s *Service) SubmitItem(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) error {
		it, err := lockItem(ctx, tx, id, u.ID, version)
		if err != nil {
			return err
		}
		if it.RevisionID == nil {
			return httpx.ErrConflict
		}
		var name, spec, unit string
		var active bool
		if err := tx.QueryRow(ctx, `UPDATE inventory.item_revisions SET status = 'PENDING_APPROVAL' WHERE id = $1 RETURNING name, spec, unit, is_active`, it.RevisionID).
			Scan(&name, &spec, &unit, &active); err != nil {
			return err
		}
		if active {
			if err := noDuplicate(ctx, tx, id, name, spec, unit); err != nil {
				return err
			}
		}
		title := "สร้างรหัสสินค้า " + name
		switch {
		case it.approvedBefore() && !active:
			title = "ปิดใช้รหัสสินค้า " + name
		case it.approvedBefore():
			title = "แก้ไขรหัสสินค้า " + name
		}
		_, err = tx.Exec(ctx, `
			UPDATE inventory.items SET status = CASE WHEN status IN ('ACTIVE','INACTIVE') THEN status ELSE 'PENDING_APPROVAL' END, version = version + 1 WHERE id = $1`, id)
		if db.Violates(err, "items_no_duplicate") {
			return errDuplicateItem
		}
		if err != nil {
			return err
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docItem, DocID: id, DocNo: it.Code, Title: title, Variant: "ANY", CreatedBy: u.ID})
	})
	if err != nil {
		return err
	}
	return s.respondItem(w, r, http.StatusOK, id)
}

var errDuplicateItem = httpx.NewError(http.StatusConflict, "DUPLICATE_ITEM", "มีรหัสสินค้าอื่นที่ชื่อ สเปก และหน่วยซ้ำกันแล้ว")

func (s *Service) onItemDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, _ uuid.UUID) error {
	if outcome != approval.Approved {
		if _, err := tx.Exec(ctx, `UPDATE inventory.item_revisions SET status = $2 WHERE item_id = $1 AND status = 'PENDING_APPROVAL'`, id, outcome); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `
			UPDATE inventory.items SET status = CASE WHEN status IN ('ACTIVE','INACTIVE') THEN status ELSE $2 END, version = version + 1 WHERE id = $1`, id, outcome)
		return err
	}
	_, err := tx.Exec(ctx, `
		WITH r AS (UPDATE inventory.item_revisions SET status = 'APPROVED' WHERE item_id = $1 AND status = 'PENDING_APPROVAL' RETURNING *)
		UPDATE inventory.items i SET name = r.name, spec = r.spec, unit = r.unit, item_type = r.item_type, reference_price = r.reference_price,
		  qty_tolerance_pct = r.qty_tolerance_pct, status = CASE WHEN r.is_active THEN 'ACTIVE' ELSE 'INACTIVE' END, version = i.version + 1
		FROM r WHERE i.id = r.item_id`, id)
	if db.Violates(err, "items_no_duplicate") {
		return errDuplicateItem
	}
	return err
}
