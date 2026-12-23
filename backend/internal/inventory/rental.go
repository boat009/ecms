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
	"ecms/backend/internal/platform/notify"
	"ecms/backend/internal/platform/valid"
)

const (
	docRentalRate = "RENTAL_RATE"
	docRental     = "EQUIPMENT_RENTAL"
	ruleParameter = "CONTROL_PARAMETER" // MD อนุมัติค่าที่ใช้ควบคุมต้นทุนทั้งบริษัท
)

var errNoRate = httpx.NewError(http.StatusUnprocessableEntity, "NO_RENTAL_RATE", "อุปกรณ์ในใบนี้ยังไม่มีอัตราค่าเช่าที่อนุมัติ")

// RentalRateInput อัตราฐานต้นทุน คือค่าเสื่อมบวกซ่อมบำรุงต่อหน่วยต่อวัน ไม่บวกกำไร (FR-6.2)
type RentalRateInput struct {
	ItemID        uuid.UUID       `json:"itemId"`
	Depreciation  decimal.Decimal `json:"depreciation"`
	Maintenance   decimal.Decimal `json:"maintenance"`
	EffectiveFrom string          `json:"effectiveFrom"`
	Version       int             `json:"version"`
}

func (in RentalRateInput) validate() error {
	f := valid.Fields{}
	f.Check(in.ItemID != uuid.Nil, "itemId", "โปรดเลือกอุปกรณ์")
	f.Check(valid.Decimal(in.Depreciation, 2), "depreciation", "ต้องไม่ติดลบและมีทศนิยมไม่เกิน 2 ตำแหน่ง")
	f.Check(valid.Decimal(in.Maintenance, 2), "maintenance", "ต้องไม่ติดลบและมีทศนิยมไม่เกิน 2 ตำแหน่ง")
	f.Check(in.Depreciation.Add(in.Maintenance).Sign() > 0, "depreciation", "อัตรารวมต้องมากกว่า 0")
	f.Check(valid.Date(in.EffectiveFrom) && in.EffectiveFrom >= db.Today(), "effectiveFrom", "วันเริ่มใช้ต้องไม่ก่อนวันนี้")
	return f.Err()
}

type RentalRate struct {
	ID            uuid.UUID       `json:"id"`
	DocNo         string          `json:"docNo"`
	ItemID        uuid.UUID       `json:"itemId"`
	ItemCode      string          `json:"itemCode"`
	ItemName      string          `json:"itemName"`
	Unit          string          `json:"unit"`
	Depreciation  decimal.Decimal `json:"depreciation"`
	Maintenance   decimal.Decimal `json:"maintenance"`
	RatePerDay    decimal.Decimal `json:"ratePerDay"`
	EffectiveFrom string          `json:"effectiveFrom"`
	Status        string          `json:"status"`
	CreatedBy     string          `json:"createdBy"`
	Version       int             `json:"version"`
	CreatorID     uuid.UUID       `json:"-"`
}

const rentalRateSQL = `
	SELECT r.id, r.doc_no, i.id, i.code, i.name || ' ' || i.spec, i.unit, r.depreciation, r.maintenance, r.rate_per_day, r.effective_from::text, r.status, u.display_name, r.version, r.created_by
	FROM inventory.equipment_rental_rates r JOIN inventory.items i ON i.id = r.item_id JOIN iam.users u ON u.id = r.created_by`

func (s *Service) ListRentalRates(w http.ResponseWriter, r *http.Request) error {
	var out []RentalRate
	err := s.db.InTx(r.Context(), db.Scope{}, func(tx pgx.Tx) (err error) {
		out, err = db.List[RentalRate](r.Context(), tx, rentalRateSQL+` ORDER BY i.code, r.effective_from DESC, r.created_at DESC LIMIT 500`)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

func (s *Service) GetRentalRate(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondRentalRate(w, r, http.StatusOK, id)
}

func (s *Service) respondRentalRate(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var d struct {
		RentalRate
		CanEdit bool                `json:"canEdit"`
		Route   *approval.RouteView `json:"route"`
	}
	err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) error {
		list, err := db.List[RentalRate](ctx, tx, rentalRateSQL+` WHERE r.id = $1`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return httpx.ErrNotFound
		}
		d.RentalRate = list[0]
		d.CanEdit = d.CreatorID == u.ID && editable(d.Status)
		d.Route, err = approval.LatestRoute(ctx, tx, docRentalRate, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, status, d)
}

func checkReusable(ctx context.Context, tx pgx.Tx, item uuid.UUID) (ok bool, err error) {
	err = tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM inventory.items WHERE id = $1 AND item_type = 'REUSABLE' AND status IN ('ACTIVE','INACTIVE'))`, item).Scan(&ok)
	return ok, err
}

func (in RentalRateInput) check(ctx context.Context, tx pgx.Tx) error {
	ok, err := checkReusable(ctx, tx, in.ItemID)
	if err == nil && !ok {
		err = httpx.Invalid(map[string]string{"itemId": "เลือกได้เฉพาะอุปกรณ์หมุนเวียนที่เปิดใช้งาน"})
	}
	return err
}

func (s *Service) CreateRentalRate(w http.ResponseWriter, r *http.Request) error {
	var in RentalRateInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var id uuid.UUID
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (id uuid.UUID, err error) {
			if err := in.check(ctx, tx); err != nil {
				return id, err
			}
			docNo, err := db.NextDocNo(ctx, tx, "RR")
			if err != nil {
				return id, err
			}
			if err := tx.QueryRow(ctx, `
				INSERT INTO inventory.equipment_rental_rates (doc_no, item_id, depreciation, maintenance, rate_per_day, effective_from, created_by)
				VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`, docNo, in.ItemID, in.Depreciation, in.Maintenance, in.Depreciation.Add(in.Maintenance), in.EffectiveFrom, u.ID).Scan(&id); err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docRentalRate, id.String(), map[string]any{"doc_no": docNo, "depreciation": in.Depreciation, "maintenance": in.Maintenance})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondRentalRate(w, r, http.StatusCreated, id)
}

type lockedRate struct {
	Creator       uuid.UUID
	DocNo, Status string
	Title         string
	Rate          decimal.Decimal
	Version       int
}

func lockRate(ctx context.Context, tx pgx.Tx, id uuid.UUID) (d lockedRate, err error) {
	err = tx.QueryRow(ctx, `
		SELECT r.created_by, r.doc_no, r.status, i.code || ' ' || i.name, r.rate_per_day, r.version FROM inventory.equipment_rental_rates r JOIN inventory.items i ON i.id = r.item_id
		WHERE r.id = $1 FOR UPDATE OF r`, id).Scan(&d.Creator, &d.DocNo, &d.Status, &d.Title, &d.Rate, &d.Version)
	if errors.Is(err, pgx.ErrNoRows) {
		err = httpx.ErrNotFound
	}
	return d, err
}

func draftRate(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, version int) (lockedRate, error) {
	d, err := lockRate(ctx, tx, id)
	switch {
	case err != nil:
		return d, err
	case d.Creator != u.ID:
		return d, httpx.ErrForbidden
	case d.Version != version || !editable(d.Status):
		return d, httpx.ErrConflict
	}
	return d, nil
}

func (s *Service) UpdateRentalRate(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in RentalRateInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		d, err := draftRate(ctx, tx, u, id, in.Version)
		if err != nil {
			return err
		}
		if err := in.check(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE inventory.equipment_rental_rates SET item_id = $2, depreciation = $3, maintenance = $4, rate_per_day = $5, effective_from = $6, version = version + 1 WHERE id = $1`,
			id, in.ItemID, in.Depreciation, in.Maintenance, in.Depreciation.Add(in.Maintenance), in.EffectiveFrom); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docRentalRate, id.String(), map[string]any{"doc_no": d.DocNo, "depreciation": in.Depreciation, "maintenance": in.Maintenance})
	})
	if err != nil {
		return err
	}
	return s.respondRentalRate(w, r, http.StatusOK, id)
}

func (s *Service) SubmitRentalRate(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		d, err := draftRate(ctx, tx, u, id, version)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE inventory.equipment_rental_rates SET status = 'PENDING_APPROVAL', version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docRentalRate, RuleType: ruleParameter, DocID: id, DocNo: d.DocNo, Title: "ค่าเช่าต่อวัน " + d.Title, Variant: "ANY", Amount: d.Rate, RoutedAmount: d.Rate, CreatedBy: u.ID})
	})
	if err != nil {
		return err
	}
	return s.respondRentalRate(w, r, http.StatusOK, id)
}

// onRentalRateDecided อัตราใหม่ไม่ย้อนหลัง ถ้าอนุมัติช้ากว่าวันเริ่มใช้ ให้เริ่มวันที่อนุมัติ
func (s *Service) onRentalRateDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, actor uuid.UUID) error {
	if _, err := lockRate(ctx, tx, id); err != nil {
		return err
	}
	if outcome != approval.Approved {
		_, err := tx.Exec(ctx, `UPDATE inventory.equipment_rental_rates SET status = $2, version = version + 1 WHERE id = $1`, id, outcome)
		return err
	}
	_, err := tx.Exec(ctx, `
		UPDATE inventory.equipment_rental_rates SET status = 'APPROVED', effective_from = greatest(effective_from, $2::date), approved_by = $3, version = version + 1 WHERE id = $1`, id, db.Today(), actor)
	if db.Violates(err, "equipment_rental_rates_effective") {
		return httpx.NewError(http.StatusConflict, "RATE_EXISTS", "อุปกรณ์นี้มีอัตราที่เริ่มใช้วันเดียวกันแล้ว โปรดส่งกลับให้ผู้จัดทำเปลี่ยนวันเริ่มใช้")
	}
	return err
}

// ---- คิดค่าเช่า

type dailyRate struct {
	From string
	Rate decimal.Decimal
}

// rates คืนอัตราที่อนุมัติแล้วของอุปกรณ์ เรียงตามวันเริ่มใช้
func rates(ctx context.Context, tx pgx.Tx, item uuid.UUID) ([]dailyRate, error) {
	list, err := db.List[dailyRate](ctx, tx, `
		SELECT effective_from::text, rate_per_day FROM inventory.equipment_rental_rates WHERE item_id = $1 AND status = 'APPROVED' ORDER BY effective_from`, item)
	if err == nil && len(list) == 0 {
		err = errNoRate
	}
	return list, err
}

type rentalSegment struct {
	From, Until time.Time
	Rate        decimal.Decimal
}

// segments แบ่งช่วง [from, until) ตามเดือนและวันที่เปลี่ยนอัตรา เพื่อให้ค่าเช่าลงบัญชีถูกงวด วันก่อนอัตราแรกใช้อัตราแรก
func segments(list []dailyRate, from, until time.Time) []rentalSegment {
	out := []rentalSegment{}
	for day := from; day.Before(until); day = day.AddDate(0, 0, 1) {
		rate := list[0].Rate
		for _, r := range list {
			if r.From <= day.Format(time.DateOnly) {
				rate = r.Rate
			}
		}
		next := day.AddDate(0, 0, 1)
		if n := len(out) - 1; n >= 0 && day.Day() != 1 && out[n].Rate.Equal(rate) {
			out[n].Until = next
			continue
		}
		out = append(out, rentalSegment{day, next, rate})
	}
	return out
}

func parseDay(s string) time.Time {
	t, _ := time.Parse(time.DateOnly, s) // ค่ามาจากคอลัมน์ date หรือผ่าน valid.Date แล้ว
	return t
}

// estimateRent ประมาณค่าเช่าถึงวันที่วางแผนคืน ใช้เลือกเส้นทางอนุมัติ
func estimateRent(ctx context.Context, tx pgx.Tx, lines []stoLine, until string) (total decimal.Decimal, err error) {
	for _, l := range lines {
		list, err := rates(ctx, tx, l.ItemID)
		if err != nil {
			return total, err
		}
		for _, seg := range segments(list, parseDay(db.Today()), parseDay(until)) {
			total = total.Add(RentalCharge(l.Qty, seg.Rate, seg.From, seg.Until))
		}
	}
	return total, nil
}

type holding struct {
	ID, ItemID, ProjectID, WBSID uuid.UUID
	Qty, BookValue               decimal.Decimal
	OnSiteFrom, ChargedUntil     string
	Status                       string
}

// lockHoldings ล็อกงบของทุก WBS ก่อน แล้วจึงล็อกทะเบียน ทุกเอกสารและงานรายวันใช้ลำดับเดียวกันเพื่อไม่ให้เกิด deadlock
func lockHoldings(ctx context.Context, tx pgx.Tx, ids ...uuid.UUID) (map[uuid.UUID]*holding, error) {
	type place struct{ ProjectID, WBSID uuid.UUID }
	places, err := db.List[place](ctx, tx, `SELECT DISTINCT project_id, wbs_id FROM inventory.equipment_holdings WHERE id = ANY ($1) ORDER BY 1, 2`, ids)
	if err != nil {
		return nil, err
	}
	for _, p := range places {
		if _, err := cost.Lock(ctx, tx, p.ProjectID, p.WBSID); err != nil {
			return nil, err
		}
	}
	list, err := db.List[holding](ctx, tx, `
		SELECT id, item_id, project_id, wbs_id, qty, book_value, on_site_from::text, charged_until::text, status FROM inventory.equipment_holdings WHERE id = ANY ($1) ORDER BY id FOR UPDATE`, ids)
	if err != nil {
		return nil, err
	}
	out := map[uuid.UUID]*holding{}
	for i := range list {
		out[list[i].ID] = &list[i]
	}
	return out, nil
}

// split แยกแถวทะเบียนเมื่อเคลื่อนย้ายบางส่วน แถวเดิมเหลือ qty ส่วนที่เหลืออยู่ไซต์ต่อในแถวใหม่ ประวัติค่าเช่าอยู่กับแถวเดิม
func (h *holding) split(ctx context.Context, tx pgx.Tx, qty decimal.Decimal) (rest uuid.UUID, err error) {
	if qty.Equal(h.Qty) {
		return uuid.Nil, nil
	}
	_, value, err := Stock{Qty: h.Qty, Value: h.BookValue}.Take(qty)
	if err != nil {
		return rest, err
	}
	if err := tx.QueryRow(ctx, `
		INSERT INTO inventory.equipment_holdings (item_id, project_id, wbs_id, out_sto_id, qty, book_value, on_site_from, charged_until)
		SELECT item_id, project_id, wbs_id, out_sto_id, qty - $2, book_value - $3, on_site_from, charged_until FROM inventory.equipment_holdings WHERE id = $1 RETURNING id`, h.ID, qty, value).Scan(&rest); err != nil {
		return rest, err
	}
	h.Qty, h.BookValue = qty, value
	_, err = tx.Exec(ctx, `UPDATE inventory.equipment_holdings SET qty = $2, book_value = $3 WHERE id = $1`, h.ID, qty, value)
	return rest, err
}

// settle คิดค่าเช่าเข้า Actual ถึงก่อนวัน until ถ้าคิดเกินไปแล้วจะคืนส่วนที่เกิน คืนเป็นจริงเมื่อค่าเช่าทำให้ WBS เริ่มเกินงบ
func (h *holding) settle(ctx context.Context, tx pgx.Tx, until string, by uuid.UUID) (crossed bool, err error) {
	if until == h.ChargedUntil {
		return false, nil
	}
	list, err := rates(ctx, tx, h.ItemID)
	if err != nil {
		return false, err
	}
	from, to, sign := h.ChargedUntil, until, decimal.NewFromInt(1)
	if until < h.ChargedUntil {
		from, to, sign = until, h.ChargedUntil, sign.Neg()
	}
	for _, seg := range segments(list, parseDay(from), parseDay(to)) {
		amount := RentalCharge(h.Qty, seg.Rate, seg.From, seg.Until).Mul(sign)
		days := sign.Mul(decimal.NewFromInt(int64(seg.Until.Sub(seg.From) / (24 * time.Hour))))
		var id uuid.UUID
		if err := tx.QueryRow(ctx, `
			INSERT INTO inventory.equipment_charges (project_id, holding_id, charged_from, charged_until, days, qty, rate_per_day, amount)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`, h.ProjectID, h.ID, seg.From, seg.Until, days.IntPart(), h.Qty, seg.Rate, amount).Scan(&id); err != nil {
			return crossed, err
		}
		last := seg.Until.AddDate(0, 0, -1).Format(time.DateOnly)
		posting, err := finance.PostingDate(ctx, tx, last)
		if err != nil {
			return crossed, err
		}
		remaining, err := cost.Post(ctx, tx, cost.Entry{ProjectID: h.ProjectID, WBSID: h.WBSID, Event: "RENTAL", SourceType: docRental, SourceID: id, Actual: amount, DocumentDate: last, PostingDate: posting, By: by})
		if err != nil {
			return crossed, err
		}
		crossed = crossed || remaining.Sign() < 0 && remaining.Add(amount).Sign() >= 0
	}
	h.ChargedUntil = until
	_, err = tx.Exec(ctx, `UPDATE inventory.equipment_holdings SET charged_until = $2 WHERE id = $1`, h.ID, until)
	return crossed, err
}

// AccrueRent คิดค่าเช่าของอุปกรณ์ที่ยังอยู่กับโครงการถึงเมื่อวาน ทำซ้ำได้โดยไม่คิดเงินซ้ำ คืนจำนวนรายการที่คิด
func (s *Service) AccrueRent(ctx context.Context) (int, error) {
	var due []uuid.UUID
	if err := s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) (err error) {
		due, err = listIDs(ctx, tx, `SELECT id FROM inventory.equipment_holdings WHERE status IN ('ON_SITE','RETURNING') AND charged_until < $1 ORDER BY id`, db.Today())
		return err
	}); err != nil {
		return 0, err
	}
	for i, id := range due {
		if err := s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
			held, err := lockHoldings(ctx, tx, id)
			if err != nil {
				return err
			}
			h := held[id]
			if !slices.Contains([]string{"ON_SITE", "RETURNING"}, h.Status) || h.ChargedUntil >= db.Today() {
				return nil
			}
			crossed, err := h.settle(ctx, tx, db.Today(), audit.SystemUser)
			if err != nil || !crossed {
				return err
			}
			return notify.ProjectPM(ctx, tx, h.ProjectID, "RENTAL_OVER_BUDGET", "ค่าเช่าอุปกรณ์ทำให้ WBS เกินงบ", "/equipment")
		}); err != nil {
			return i, err
		}
	}
	return len(due), nil
}
