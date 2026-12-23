package inventory

import (
	"context"
	"errors"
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
	"ecms/backend/internal/platform/valid"
)

const (
	docEquipmentLoss = "EQUIPMENT_LOSS"
	ruleLoss         = "REWORK_LOSS" // TOA #10
)

// LossInput สูญหายคิดตามมูลค่าตามบัญชี ชำรุดคิดตามค่าซ่อมที่ผู้รายงานระบุ
type LossInput struct {
	HoldingID uuid.UUID       `json:"holdingId"`
	Kind      string          `json:"kind"`
	Qty       decimal.Decimal `json:"qty"`
	Amount    decimal.Decimal `json:"amount"`
	FoundOn   string          `json:"foundOn"`
	Reason    string          `json:"reason"`
	Version   int             `json:"version"`
}

func (in *LossInput) validate() error {
	f := valid.Fields{}
	f.Check(in.HoldingID != uuid.Nil, "holdingId", "โปรดเลือกอุปกรณ์")
	f.Check(in.Kind == "LOST" || in.Kind == "DAMAGED", "kind", "เลือกสูญหายหรือชำรุด")
	f.Check(in.Qty.Sign() > 0 && valid.Decimal(in.Qty, 4), "qty", "จำนวนต้องมากกว่า 0 และมีทศนิยมไม่เกิน 4 ตำแหน่ง")
	f.Check(in.Kind != "DAMAGED" || in.Amount.Sign() > 0 && valid.Decimal(in.Amount, 2), "amount", "โปรดระบุค่าซ่อม มีทศนิยมไม่เกิน 2 ตำแหน่ง")
	f.Check(valid.Date(in.FoundOn) && in.FoundOn <= db.Today(), "foundOn", "ต้องเป็นวันที่ไม่เกินวันนี้")
	f.Text(&in.Reason, "reason", "โปรดระบุเหตุการณ์")
	return f.Err()
}

type Loss struct {
	ID          uuid.UUID        `json:"id"`
	DocNo       string           `json:"docNo"`
	ProjectID   uuid.UUID        `json:"projectId"`
	ProjectCode string           `json:"projectCode"`
	ProjectName string           `json:"projectName"`
	HoldingID   uuid.UUID        `json:"holdingId"`
	ItemCode    string           `json:"itemCode"`
	ItemName    string           `json:"itemName"`
	Unit        string           `json:"unit"`
	Kind        string           `json:"kind"`
	Qty         decimal.Decimal  `json:"qty"`
	Amount      *decimal.Decimal `json:"amount"`
	FoundOn     string           `json:"foundOn"`
	Reason      string           `json:"reason"`
	Status      string           `json:"status"`
	CreatedBy   string           `json:"createdBy"`
	CreatedAt   time.Time        `json:"createdAt"`
	Version     int              `json:"version"`
	CreatorID   uuid.UUID        `json:"-"`
}

const lossSQL = `
	SELECT l.id, l.doc_no, p.id, p.code, p.name, l.holding_id, i.code, i.name || ' ' || i.spec, i.unit, l.kind, l.qty, l.amount, l.found_on::text, l.reason, l.status, u.display_name, l.created_at, l.version, l.created_by
	FROM inventory.equipment_losses l JOIN project.projects p ON p.id = l.project_id JOIN inventory.equipment_holdings h ON h.id = l.holding_id JOIN inventory.items i ON i.id = h.item_id JOIN iam.users u ON u.id = l.created_by`

// hide ซ่อนมูลค่าตามบัญชีจากหน้างาน ค่าซ่อมที่หน้างานกรอกเองยังเห็นได้
func (l *Loss) hide(u *auth.User) {
	if u.HidesCost && l.Kind == "LOST" {
		l.Amount = nil
	}
}

func (s *Service) ListLosses(w http.ResponseWriter, r *http.Request) error {
	u := auth.Current(r.Context())
	var out []Loss
	err := s.db.InTx(r.Context(), u.Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[Loss](r.Context(), tx, lossSQL+` ORDER BY l.created_at DESC, l.id LIMIT 300`)
		return err
	})
	if err != nil {
		return err
	}
	for i := range out {
		out[i].hide(u)
	}
	return httpx.JSON(w, http.StatusOK, out)
}

func (s *Service) GetLoss(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondLoss(w, r, http.StatusOK, id)
}

func (s *Service) respondLoss(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var d struct {
		Loss
		CanEdit bool                `json:"canEdit"`
		Route   *approval.RouteView `json:"route"`
	}
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		list, err := db.List[Loss](ctx, tx, lossSQL+` WHERE l.id = $1`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return httpx.ErrNotFound
		}
		d.Loss = list[0]
		d.hide(u)
		d.CanEdit = d.CreatorID == u.ID && editable(d.Status)
		d.Route, err = approval.LatestRoute(ctx, tx, docEquipmentLoss, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, status, d)
}

// resolve ตรวจรายการในทะเบียนและตีราคาตามมูลค่าที่เหลือ ต้องล็อก holding ก่อน
func (in LossInput) resolve(h *holding) (decimal.Decimal, error) {
	f := valid.Fields{}
	if h == nil || h.Status != "ON_SITE" && (h.Status != "RETURNING" || in.Kind == "LOST") {
		f.Check(false, "holdingId", "อุปกรณ์นี้ไม่ได้อยู่ที่ไซต์แล้ว")
		return decimal.Zero, f.Err()
	}
	f.Check(in.FoundOn >= h.OnSiteFrom, "foundOn", "ต้องไม่ก่อนวันที่รับอุปกรณ์เข้าไซต์")
	if in.Qty.GreaterThan(h.Qty) {
		f.Check(false, "qty", "ระบุได้ไม่เกินที่มีในทะเบียน "+h.Qty.String())
		return decimal.Zero, f.Err()
	}
	_, value, err := Stock{Qty: h.Qty, Value: h.BookValue}.Take(in.Qty)
	if err != nil {
		return value, err
	}
	if in.Kind == "LOST" {
		return value, f.Err()
	}
	f.Check(in.Amount.LessThanOrEqual(value), "amount", "ค่าซ่อมสูงกว่ามูลค่าตามบัญชี โปรดรายงานเป็นสูญหายแทน")
	return in.Amount, f.Err()
}

func (in LossInput) insert(ctx context.Context, tx pgx.Tx, project uuid.UUID, amount decimal.Decimal, by uuid.UUID) (id uuid.UUID, err error) {
	docNo, err := db.NextDocNo(ctx, tx, "EL")
	if err != nil {
		return id, err
	}
	if err := tx.QueryRow(ctx, `
		INSERT INTO inventory.equipment_losses (doc_no, project_id, holding_id, kind, qty, amount, found_on, reason, created_by) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`,
		docNo, project, in.HoldingID, in.Kind, in.Qty, amount, in.FoundOn, in.Reason, by).Scan(&id); err != nil {
		return id, err
	}
	return id, audit.Write(ctx, tx, by, "CREATE", docEquipmentLoss, id.String(), map[string]any{"doc_no": docNo, "kind": in.Kind, "qty": in.Qty, "amount": amount})
}

func (s *Service) CreateLoss(w http.ResponseWriter, r *http.Request) error {
	var in LossInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if !u.HasRole(append(slices.Clone(siteStaff), "PM")...) {
		return httpx.ErrForbidden
	}
	var id uuid.UUID
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (id uuid.UUID, err error) {
			held, err := lockHoldings(ctx, tx, in.HoldingID)
			if err != nil {
				return id, err
			}
			amount, err := in.resolve(held[in.HoldingID])
			if err != nil {
				return id, err
			}
			return in.insert(ctx, tx, held[in.HoldingID].ProjectID, amount, u.ID)
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondLoss(w, r, http.StatusCreated, id)
}

type lockedLoss struct {
	LossInput
	ProjectID, Creator uuid.UUID
	DocNo, Status      string
}

// lockLoss ล็อกงบและทะเบียนก่อนใบรายงานเสมอ
func lockLoss(ctx context.Context, tx pgx.Tx, id uuid.UUID) (d lockedLoss, h *holding, err error) {
	if err = tx.QueryRow(ctx, `SELECT holding_id FROM inventory.equipment_losses WHERE id = $1`, id).Scan(&d.HoldingID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			err = httpx.ErrNotFound
		}
		return d, nil, err
	}
	held, err := lockHoldings(ctx, tx, d.HoldingID)
	if err != nil {
		return d, nil, err
	}
	err = tx.QueryRow(ctx, `
		SELECT project_id, created_by, doc_no, status, kind, qty, amount, found_on::text, reason, version FROM inventory.equipment_losses WHERE id = $1 FOR UPDATE`, id).
		Scan(&d.ProjectID, &d.Creator, &d.DocNo, &d.Status, &d.Kind, &d.Qty, &d.Amount, &d.FoundOn, &d.Reason, &d.Version)
	return d, held[d.HoldingID], err
}

func (d lockedLoss) editableBy(u *auth.User, version int) error {
	switch {
	case d.Creator != u.ID:
		return httpx.ErrForbidden
	case d.Version != version || !editable(d.Status):
		return httpx.ErrConflict
	}
	return nil
}

func (s *Service) UpdateLoss(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in LossInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		d, h, err := lockLoss(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := d.editableBy(u, in.Version); err != nil {
			return err
		}
		if in.HoldingID != d.HoldingID {
			return httpx.Invalid(map[string]string{"holdingId": "เปลี่ยนอุปกรณ์ไม่ได้ โปรดทำรายงานใหม่"})
		}
		amount, err := in.resolve(h)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE inventory.equipment_losses SET kind = $2, qty = $3, amount = $4, found_on = $5, reason = $6, version = version + 1 WHERE id = $1`,
			id, in.Kind, in.Qty, amount, in.FoundOn, in.Reason); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docEquipmentLoss, id.String(), map[string]any{"doc_no": d.DocNo, "kind": in.Kind, "qty": in.Qty, "amount": amount})
	})
	if err != nil {
		return err
	}
	return s.respondLoss(w, r, http.StatusOK, id)
}

func (s *Service) SubmitLoss(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		d, h, err := lockLoss(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := d.editableBy(u, version); err != nil {
			return err
		}
		amount, err := d.resolve(h)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE inventory.equipment_losses SET status = 'PENDING_APPROVAL', amount = $2, version = version + 1 WHERE id = $1`, id, amount); err != nil {
			return err
		}
		title := "อุปกรณ์สูญหาย: "
		if d.Kind == "DAMAGED" {
			title = "อุปกรณ์ชำรุด: "
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{
			DocType: docEquipmentLoss, RuleType: ruleLoss, DocID: id, DocNo: d.DocNo, Title: title + d.Reason, Variant: "ANY", ProjectID: &d.ProjectID, Amount: amount, RoutedAmount: amount, CreatedBy: u.ID,
		})
	})
	if err != nil {
		return err
	}
	return s.respondLoss(w, r, http.StatusOK, id)
}

// onLossDecided ลงต้นทุนจริงโดยไม่นับใน POC ของที่สูญหายหยุดคิดค่าเช่าตั้งแต่วันที่พบและออกจากทะเบียน (FR-6.2)
func (s *Service) onLossDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, actor uuid.UUID) error {
	d, h, err := lockLoss(ctx, tx, id)
	if err != nil {
		return err
	}
	amount := d.Amount
	if outcome == approval.Approved {
		if amount, err = d.resolve(h); isInvalid(err) {
			return httpx.NewError(http.StatusConflict, "HOLDING_CHANGED", "ทะเบียนอุปกรณ์เปลี่ยนไปแล้ว โปรดส่งกลับให้ผู้รายงานแก้")
		} else if err != nil {
			return err
		}
		if d.Kind == "LOST" {
			if _, err := h.split(ctx, tx, d.Qty); err != nil {
				return err
			}
			if _, err := h.settle(ctx, tx, d.FoundOn, actor); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE inventory.equipment_holdings SET status = 'LOST', returned_on = $2 WHERE id = $1`, h.ID, d.FoundOn); err != nil {
				return err
			}
		}
		posting, err := finance.PostingDate(ctx, tx, d.FoundOn)
		if err != nil {
			return err
		}
		if _, err := cost.Post(ctx, tx, cost.Entry{ProjectID: h.ProjectID, WBSID: h.WBSID, Event: "LOSS", SourceType: docEquipmentLoss, SourceID: id, Actual: amount, ExcludeFromPOC: true,
			DocumentDate: d.FoundOn, PostingDate: posting, By: actor}); err != nil {
			return err
		}
	}
	_, err = tx.Exec(ctx, `UPDATE inventory.equipment_losses SET status = $2, amount = $3, version = version + 1 WHERE id = $1`, id, outcome, amount)
	return err
}
