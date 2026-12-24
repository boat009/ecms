package inventory

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/notify"
	"ecms/backend/internal/platform/valid"
)

const docCount = "STOCK_COUNT"

// witnessRoles คือผู้ร่วมตรวจนับจากบัญชีหรือ Internal Audit ตาม FR-3.5
var witnessRoles = []string{"SENIOR_ACCOUNTANT", "ACCOUNTING_MANAGER", "INTERNAL_AUDIT"}

type CountSummary struct {
	ID            uuid.UUID  `json:"id"`
	DocNo         string     `json:"docNo"`
	WarehouseID   uuid.UUID  `json:"warehouseId"`
	WarehouseName string     `json:"warehouseName"`
	CountDate     string     `json:"countDate"`
	Counter       string     `json:"counter"`
	Witness       string     `json:"witness"`
	Status        string     `json:"status"`
	SubmittedAt   *time.Time `json:"submittedAt"`
	ReconciledAt  *time.Time `json:"reconciledAt"`
	Version       int        `json:"version"`
	CounterID     uuid.UUID  `json:"-"`
	WitnessID     uuid.UUID  `json:"-"`
}

type CountLine struct {
	ItemID     uuid.UUID        `json:"itemId"`
	ItemCode   string           `json:"itemCode"`
	ItemName   string           `json:"itemName"`
	Unit       string           `json:"unit"`
	CountedQty *decimal.Decimal `json:"countedQty"`
	SystemQty  *decimal.Decimal `json:"systemQty"`
	Difference *decimal.Decimal `json:"difference"`
}

type Count struct {
	CountSummary
	Lines   []CountLine `json:"lines"`
	Actions []string    `json:"actions"`
}

const countSQL = `
	SELECT n.id, n.doc_no, w.id, w.name || coalesce(' ' || p.name, ''), n.count_date::text, c.display_name, t.display_name, n.status, n.submitted_at, n.reconciled_at, n.version, n.counter_id, n.witness_id
	FROM inventory.stock_counts n JOIN inventory.warehouses w ON w.id = n.warehouse_id LEFT JOIN project.projects p ON p.id = w.project_id
	JOIN iam.users c ON c.id = n.counter_id JOIN iam.users t ON t.id = n.witness_id`

func (s *Service) ListCounts(w http.ResponseWriter, r *http.Request) error {
	var out []CountSummary
	err := s.db.InTx(r.Context(), auth.Current(r.Context()).Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[CountSummary](r.Context(), tx, countSQL+` ORDER BY n.count_date DESC, n.doc_no DESC LIMIT 300`)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

func (s *Service) GetCount(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondCount(w, r, http.StatusOK, id)
}

func (s *Service) respondCount(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var n Count
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		list, err := db.List[CountSummary](ctx, tx, countSQL+` WHERE n.id = $1`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return httpx.ErrNotFound
		}
		n.CountSummary = list[0]
		// ยอดในระบบออกจากฐานข้อมูลเฉพาะหลังส่งผลนับแล้ว (Blind Count)
		n.Lines, err = db.List[CountLine](ctx, tx, `
			SELECT i.id, i.code, i.name || ' ' || i.spec, i.unit, l.counted_qty, CASE WHEN x.shown THEN l.system_qty END, CASE WHEN x.shown THEN l.counted_qty - l.system_qty END
			FROM inventory.stock_count_lines l JOIN inventory.stock_counts n ON n.id = l.count_id JOIN inventory.items i ON i.id = l.item_id
			CROSS JOIN LATERAL (SELECT n.status IN ('SUBMITTED','RECONCILED') AS shown) x WHERE l.count_id = $1 ORDER BY i.code`, id)
		return err
	})
	if err != nil {
		return err
	}
	n.Actions = []string{}
	switch {
	case n.Status == "COUNTING" && u.ID == n.CounterID:
		n.Actions = append(n.Actions, "COUNT", "CANCEL")
	case n.Status == "COUNTING" && u.ID == n.WitnessID:
		n.Actions = append(n.Actions, "CANCEL")
	case n.Status == "SUBMITTED" && u.ID == n.WitnessID:
		n.Actions = append(n.Actions, "CONFIRM", "RECOUNT")
	}
	return httpx.JSON(w, status, n)
}

type Witness struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Role string    `json:"role"`
}

func (s *Service) ListWitnesses(w http.ResponseWriter, r *http.Request) error {
	var out []Witness
	err := s.db.InTx(r.Context(), db.Scope{}, func(tx pgx.Tx) (err error) {
		out, err = db.List[Witness](r.Context(), tx, `
			SELECT DISTINCT ON (u.display_name, u.id) u.id, u.display_name, r.name_th FROM iam.user_roles ur JOIN iam.users u ON u.id = ur.user_id AND u.status = 'ACTIVE' AND NOT u.is_system
			JOIN iam.roles r ON r.code = ur.role_code WHERE ur.role_code = ANY ($1) ORDER BY u.display_name, u.id, r.code`, witnessRoles)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// keepsWarehouse บอกว่าผู้ใช้เป็นผู้ดูแลของในคลังนี้หรือไม่
func keepsWarehouse(u *auth.User, w Warehouse) bool {
	if w.ProjectID == nil {
		return u.HasRole("WAREHOUSE_OFFICER")
	}
	return u.HasRole(siteStaff...) && u.Scope.Includes(*w.ProjectID)
}

// CreateCount เริ่มตรวจนับ ถ่ายยอดในระบบไว้ทันทีและพักการรับจ่ายของคลังนี้จนกว่าจะส่งผลนับ
func (s *Service) CreateCount(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		WarehouseID uuid.UUID `json:"warehouseId"`
		WitnessID   uuid.UUID `json:"witnessId"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var id uuid.UUID
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (id uuid.UUID, err error) {
			house, err := warehouse(ctx, tx, `w.id = $1`, in.WarehouseID)
			if err != nil {
				return id, httpx.Invalid(map[string]string{"warehouseId": "โปรดเลือกคลัง"})
			}
			if house.Kind == "IN_TRANSIT" || !keepsWarehouse(u, house) {
				return id, httpx.ErrForbidden
			}
			var known bool
			if err := tx.QueryRow(ctx, `
				SELECT EXISTS (SELECT 1 FROM iam.user_roles ur JOIN iam.users u ON u.id = ur.user_id AND u.status = 'ACTIVE' WHERE ur.user_id = $1 AND ur.role_code = ANY ($2))`,
				in.WitnessID, witnessRoles).Scan(&known); err != nil {
				return id, err
			}
			if !known || in.WitnessID == u.ID {
				return id, httpx.Invalid(map[string]string{"witnessId": "ผู้ร่วมนับต้องเป็นบัญชีหรือ Internal Audit และไม่ใช่ผู้นับ"})
			}
			// รอเอกสารที่กำลังรับจ่ายให้จบก่อนถ่ายยอด
			if _, err := tx.Exec(ctx, `SELECT 1 FROM inventory.warehouses WHERE id = $1 FOR UPDATE`, house.ID); err != nil {
				return id, err
			}
			docNo, err := db.NextDocNo(ctx, tx, "SC")
			if err != nil {
				return id, err
			}
			if err := tx.QueryRow(ctx, `
				INSERT INTO inventory.stock_counts (doc_no, warehouse_id, count_date, counter_id, witness_id, created_by) VALUES ($1, $2, $3, $4, $5, $4) RETURNING id`,
				docNo, house.ID, db.Today(), u.ID, in.WitnessID).Scan(&id); err != nil {
				if db.Violates(err, "stock_counts_one_open") {
					return id, httpx.NewError(http.StatusConflict, "COUNT_IN_PROGRESS", "คลังนี้มีการตรวจนับที่ยังไม่จบ")
				}
				return id, err
			}
			tag, err := tx.Exec(ctx, `
				INSERT INTO inventory.stock_count_lines (count_id, item_id, system_qty)
				SELECT $1, item_id, sum(on_hand) FROM inventory.stock_balances WHERE warehouse_id = $2 GROUP BY item_id`, id, house.ID)
			if err != nil {
				return id, err
			}
			if tag.RowsAffected() == 0 {
				return id, httpx.Invalid(map[string]string{"warehouseId": "คลังนี้ยังไม่เคยมีของ จึงไม่มีรายการให้นับ"})
			}
			if err := notify.User(ctx, tx, in.WitnessID, "COUNT_STARTED", "เชิญร่วมตรวจนับ "+house.Name, "/stock-counts/"+id.String()); err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docCount, id.String(), map[string]any{"doc_no": docNo, "warehouse": house.Code, "witness_id": in.WitnessID})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondCount(w, r, http.StatusCreated, id)
}

type lockedCount struct {
	DocNo, Status    string
	Counter, Witness uuid.UUID
	Version          int
}

func (s *Service) changeCount(w http.ResponseWriter, r *http.Request, id uuid.UUID, change func(context.Context, pgx.Tx, *auth.User, lockedCount) error) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		var n lockedCount
		// join คลังเพื่อให้ RLS จำกัดเฉพาะคลังในขอบเขตของผู้ใช้
		err := tx.QueryRow(ctx, `
			SELECT n.doc_no, n.status, n.counter_id, n.witness_id, n.version FROM inventory.stock_counts n JOIN inventory.warehouses w ON w.id = n.warehouse_id WHERE n.id = $1 FOR UPDATE OF n`, id).
			Scan(&n.DocNo, &n.Status, &n.Counter, &n.Witness, &n.Version)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		}
		if err != nil {
			return err
		}
		return change(ctx, tx, u, n)
	})
	if err != nil {
		return err
	}
	return s.respondCount(w, r, http.StatusOK, id)
}

// SaveCount บันทึกผลนับ submit เป็นจริงคือส่งผล หลังจากนั้นระบบจึงเปิดยอดในระบบและปลดการพักคลัง
func (s *Service) SaveCount(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Lines []struct {
			ItemID     uuid.UUID        `json:"itemId"`
			CountedQty *decimal.Decimal `json:"countedQty"`
		} `json:"lines"`
		Submit  bool `json:"submit"`
		Version int  `json:"version"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	f := valid.Fields{}
	for i, l := range in.Lines {
		f.Check(l.CountedQty == nil || valid.Decimal(*l.CountedQty, 4), fmt.Sprintf("lines.%d.countedQty", i), "จำนวนต้องไม่ติดลบและมีทศนิยมไม่เกิน 4 ตำแหน่ง")
	}
	if err := f.Err(); err != nil {
		return err
	}
	return s.changeCount(w, r, id, func(ctx context.Context, tx pgx.Tx, u *auth.User, n lockedCount) error {
		if n.Counter != u.ID {
			return httpx.ErrForbidden
		}
		if n.Status != "COUNTING" || n.Version != in.Version {
			return httpx.ErrConflict
		}
		for i, l := range in.Lines {
			tag, err := tx.Exec(ctx, `UPDATE inventory.stock_count_lines SET counted_qty = $3 WHERE count_id = $1 AND item_id = $2`, id, l.ItemID, l.CountedQty)
			if err != nil {
				return err
			}
			f.Check(tag.RowsAffected() == 1, fmt.Sprintf("lines.%d.countedQty", i), "ไม่พบรายการนี้ในใบตรวจนับ")
		}
		if in.Submit {
			var missing int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM inventory.stock_count_lines WHERE count_id = $1 AND counted_qty IS NULL`, id).Scan(&missing); err != nil {
				return err
			}
			f.Check(missing == 0, "lines", fmt.Sprintf("ยังไม่ได้กรอกผลนับ %d รายการ", missing))
		}
		if err := f.Err(); err != nil {
			return err
		}
		action := "SAVE"
		if in.Submit {
			action = "SUBMIT"
			if err := notify.User(ctx, tx, n.Witness, "COUNT_SUBMITTED", "โปรดยืนยันผลตรวจนับ "+n.DocNo, "/stock-counts/"+id.String()); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE inventory.stock_counts SET version = version + 1, status = CASE WHEN $2 THEN 'SUBMITTED' ELSE status END, submitted_at = CASE WHEN $2 THEN now() END WHERE id = $1`, id, in.Submit); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, action, docCount, id.String(), map[string]any{"doc_no": n.DocNo, "lines": in.Lines})
	})
}

// ConfirmCount ผู้ร่วมนับยืนยันผล ส่วนที่ขาดให้ทำใบ Write-off ต่อ (TOA #19A/19B)
func (s *Service) ConfirmCount(w http.ResponseWriter, r *http.Request) error {
	return s.closeCount(w, r, "SUBMITTED", "RECONCILED", "CONFIRM", func(n lockedCount, u *auth.User) bool { return u.ID == n.Witness })
}

// CancelCount ยกเลิกการนับและปลดการพักคลัง
func (s *Service) CancelCount(w http.ResponseWriter, r *http.Request) error {
	return s.closeCount(w, r, "COUNTING", "CANCELLED", "CANCEL", func(n lockedCount, u *auth.User) bool { return u.ID == n.Counter || u.ID == n.Witness })
}

// RejectCount ผู้ร่วมนับไม่ยอมรับผล ต้องเริ่มนับใหม่ เพราะทุกคนเห็นยอดในระบบของใบนี้แล้ว
func (s *Service) RejectCount(w http.ResponseWriter, r *http.Request) error {
	return s.closeCount(w, r, "SUBMITTED", "CANCELLED", "RECOUNT", func(n lockedCount, u *auth.User) bool { return u.ID == n.Witness })
}

func (s *Service) closeCount(w http.ResponseWriter, r *http.Request, from, to, action string, allowed func(lockedCount, *auth.User) bool) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	return s.changeCount(w, r, id, func(ctx context.Context, tx pgx.Tx, u *auth.User, n lockedCount) error {
		if !allowed(n, u) {
			return httpx.ErrForbidden
		}
		if n.Status != from || n.Version != version {
			return httpx.ErrConflict
		}
		if _, err := tx.Exec(ctx, `
			UPDATE inventory.stock_counts SET status = $2, version = version + 1, reconciled_at = CASE WHEN $2 = 'RECONCILED' THEN now() END WHERE id = $1`, id, to); err != nil {
			return err
		}
		if u.ID != n.Counter {
			if err := notify.User(ctx, tx, n.Counter, "COUNT_"+to, "ผลตรวจนับ "+n.DocNo+map[string]string{"RECONCILED": " ได้รับการยืนยัน", "CANCELLED": " ถูกยกเลิก"}[to], "/stock-counts/"+id.String()); err != nil {
				return err
			}
		}
		return audit.Write(ctx, tx, u.ID, action, docCount, id.String(), map[string]any{"doc_no": n.DocNo})
	})
}
