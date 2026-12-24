package accounting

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
	"github.com/xuri/excelize/v2"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/cost"
	"ecms/backend/internal/finance"
	"ecms/backend/internal/inventory"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/sheet"
	"ecms/backend/internal/platform/valid"
)

const (
	scopeProject    = "PROJECT"
	scopeStock      = "STOCK"
	maxOpeningLines = 5000
)

// OpeningLine คือยอดยกมาหนึ่งบรรทัด แบบ PROJECT ใช้ WBS ต้นทุน และภาระผูกพัน แบบ STOCK ใช้สินค้า จำนวน และมูลค่า โดยคลังหน้างานต้องมี WBS ด้วย
type OpeningLine struct {
	WBSCode   string          `json:"wbsCode"`
	WBSName   string          `json:"wbsName"`
	ItemCode  string          `json:"itemCode"`
	ItemName  string          `json:"itemName"`
	Unit      string          `json:"unit"`
	Cost      decimal.Decimal `json:"cost"`
	Committed decimal.Decimal `json:"committed"`
	Qty       decimal.Decimal `json:"qty"`
	Value     decimal.Decimal `json:"value"`
}

type OpeningSummary struct {
	ID            uuid.UUID       `json:"id"`
	DocNo         string          `json:"docNo"`
	Scope         string          `json:"scope"`
	ProjectID     *uuid.UUID      `json:"projectId"`
	WarehouseID   *uuid.UUID      `json:"warehouseId"`
	TargetCode    string          `json:"targetCode"`
	TargetName    string          `json:"targetName"`
	AsOf          string          `json:"asOf"`
	TrialBalance  decimal.Decimal `json:"trialBalance"`
	ImportedTotal decimal.Decimal `json:"importedTotal"`
	Status        string          `json:"status"`
	CreatedBy     string          `json:"createdBy"`
	CreatedAt     time.Time       `json:"createdAt"`
	CreatorID     uuid.UUID       `json:"-"`
	Version       int             `json:"version"`
}

const openingSQL = `
	SELECT o.id, o.doc_no, o.scope, o.project_id, o.warehouse_id, coalesce(p.code, w.code), coalesce(p.name, w.name), o.as_of::text, o.trial_balance_total, o.imported_total, o.status,
	  u.display_name, o.created_at, o.created_by, o.version
	FROM finance.opening_balances o JOIN iam.users u ON u.id = o.created_by LEFT JOIN project.projects p ON p.id = o.project_id LEFT JOIN inventory.warehouses w ON w.id = o.warehouse_id`

func (s *Service) ListOpenings(w http.ResponseWriter, r *http.Request) error {
	return list[OpeningSummary](s, w, r, openingSQL+` ORDER BY o.created_at DESC, o.id`)
}

type Opening struct {
	OpeningSummary
	Lines             []OpeningLine       `json:"lines"`
	CumulativeBilling decimal.Decimal     `json:"cumulativeBilling"`
	RetentionHeld     decimal.Decimal     `json:"retentionHeld"`
	AdvanceBalance    decimal.Decimal     `json:"advanceBalance"`
	PreviousPOCPct    decimal.Decimal     `json:"previousPocPct"`
	CanEdit           bool                `json:"canEdit"`
	Route             *approval.RouteView `json:"route"`
}

func (s *Service) respondOpening(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var d Opening
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		found, err := db.List[OpeningSummary](ctx, tx, openingSQL+` WHERE o.id = $1`, id)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return httpx.ErrNotFound
		}
		d.OpeningSummary = found[0]
		if err := tx.QueryRow(ctx, `SELECT lines, cumulative_billing, retention_held, advance_balance, previous_poc_pct FROM finance.opening_balances WHERE id = $1`, id).
			Scan(&d.Lines, &d.CumulativeBilling, &d.RetentionHeld, &d.AdvanceBalance, &d.PreviousPOCPct); err != nil {
			return err
		}
		d.CanEdit = d.CreatorID == u.ID && draftStatus(d.Status)
		d.Route, err = approval.LatestRoute(ctx, tx, docOpening, id, u.ID)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, status, d)
}

func (s *Service) GetOpening(w http.ResponseWriter, r *http.Request) error {
	return get(s.respondOpening)(w, r)
}

// ---- ตรวจรายการ

type openingWBS struct {
	id      uuid.UUID
	name    string
	control decimal.Decimal
}

type openingItem struct {
	id         uuid.UUID
	name, unit string
	reusable   bool
	moved      bool
}

// openingTarget คือโครงการหรือคลังที่จะยกยอดเข้า พร้อมรหัสที่ใช้ได้
type openingTarget struct {
	scope     string
	project   *uuid.UUID // โครงการของยอดยกมา หรือของคลังหน้างาน ว่างคือคลัง HQ
	warehouse uuid.UUID
	wbs       map[string]openingWBS
	items     map[string]openingItem
}

func loadTarget(ctx context.Context, tx pgx.Tx, scope string, project, warehouse *uuid.UUID) (t openingTarget, err error) {
	t = openingTarget{scope: scope, wbs: map[string]openingWBS{}, items: map[string]openingItem{}}
	switch {
	case scope == scopeProject && project != nil:
		var status string
		var used bool
		err = tx.QueryRow(ctx, `
			SELECT status, EXISTS (SELECT 1 FROM cost.budget_ledger l WHERE l.project_id = p.id AND (l.delta_committed, l.delta_uninstalled, l.delta_actual) <> (0, 0, 0) AND l.source_type <> 'OPENING_BALANCE')
			FROM project.projects p WHERE id = $1`, project).Scan(&status, &used)
		if errors.Is(err, pgx.ErrNoRows) {
			return t, httpx.Invalid(map[string]string{"projectId": "โปรดเลือกโครงการ"})
		}
		if err != nil {
			return t, err
		}
		if status == "CLOSED" || used {
			return t, httpx.Invalid(map[string]string{"projectId": "โครงการนี้ปิดแล้วหรือเริ่มลงต้นทุนในระบบแล้ว จึงนำเข้ายอดยกมาไม่ได้"})
		}
		t.project = project
	case scope == scopeStock && warehouse != nil:
		var kind string
		err = tx.QueryRow(ctx, `SELECT kind, project_id FROM inventory.warehouses WHERE id = $1`, warehouse).Scan(&kind, &t.project)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && kind == "IN_TRANSIT" {
			return t, httpx.Invalid(map[string]string{"warehouseId": "โปรดเลือกคลัง HQ หรือคลังหน้างาน"})
		}
		if err != nil {
			return t, err
		}
		t.warehouse = *warehouse
		var code string
		var i openingItem
		rows, err := tx.Query(ctx, `
			SELECT i.id, i.code, trim(i.name || ' ' || i.spec), i.unit, i.item_type = 'REUSABLE', EXISTS (SELECT 1 FROM inventory.stock_movements m WHERE m.warehouse_id = $1 AND m.item_id = i.id)
			FROM inventory.items i WHERE i.status = 'ACTIVE'`, warehouse)
		if err != nil {
			return t, err
		}
		if _, err := pgx.ForEachRow(rows, []any{&i.id, &code, &i.name, &i.unit, &i.reusable, &i.moved}, func() error { t.items[code] = i; return nil }); err != nil {
			return t, err
		}
	default:
		return t, httpx.Invalid(map[string]string{"scope": "โปรดเลือกโครงการหรือคลังที่จะยกยอดเข้า"})
	}
	if t.project == nil {
		return t, nil
	}
	var code string
	var b openingWBS
	rows, err := tx.Query(ctx, `SELECT w.id, w.code, w.name_th, b.control_budget FROM cost.project_budgets b JOIN project.wbs_codes w ON w.id = b.wbs_id WHERE b.project_id = $1`, t.project)
	if err != nil {
		return t, err
	}
	if _, err := pgx.ForEachRow(rows, []any{&b.id, &code, &b.name, &b.control}, func() error { t.wbs[code] = b; return nil }); err != nil {
		return t, err
	}
	if len(t.wbs) == 0 {
		return t, httpx.Invalid(map[string]string{"projectId": "โครงการนี้ยังไม่มี Control Budget โปรดนำเข้าและอนุมัติ BOQ ก่อน"})
	}
	return t, nil
}

// check ตรวจทุกบรรทัดและเติมชื่อจากระบบ add รับลำดับบรรทัด ช่อง และข้อความ (FR-5.6)
func (t openingTarget) check(lines []OpeningLine, add func(line int, field, message string)) (total decimal.Decimal) {
	seen := map[string]bool{}
	for i := range lines {
		l := &lines[i]
		l.WBSCode, l.ItemCode = strings.ToUpper(strings.TrimSpace(l.WBSCode)), strings.ToUpper(strings.TrimSpace(l.ItemCode))
		l.WBSName, l.ItemName, l.Unit = "", "", ""
		if seen[l.WBSCode+"\x00"+l.ItemCode] {
			add(i, "wbsCode", "มีรายการนี้แล้วในบรรทัดก่อนหน้า")
		}
		seen[l.WBSCode+"\x00"+l.ItemCode] = true
		if t.project != nil {
			w, ok := t.wbs[l.WBSCode]
			l.WBSName = w.name
			if !ok {
				add(i, "wbsCode", "WBS "+l.WBSCode+" ไม่มี Control Budget ในโครงการนี้")
			} else if t.scope == scopeProject && l.Committed.GreaterThan(w.control) {
				add(i, "committed", "Committed ยกมาสูงกว่า Control Budget "+w.control.StringFixed(2)+" บาท")
			}
		} else {
			l.WBSCode = ""
		}
		if t.scope == scopeProject {
			l.ItemCode, l.Qty, l.Value = "", decimal.Zero, decimal.Zero
			if !valid.Decimal(l.Cost, 2) {
				add(i, "cost", "ต้นทุนสะสมต้องไม่ติดลบและมีทศนิยมไม่เกิน 2 ตำแหน่ง")
			}
			if !valid.Decimal(l.Committed, 2) {
				add(i, "committed", "Committed ต้องไม่ติดลบและมีทศนิยมไม่เกิน 2 ตำแหน่ง")
			}
			total = total.Add(l.Cost)
			continue
		}
		l.Cost, l.Committed = decimal.Zero, decimal.Zero
		item, ok := t.items[l.ItemCode]
		l.ItemName, l.Unit = item.name, item.unit
		switch {
		case !ok:
			add(i, "itemCode", "ไม่พบสินค้า "+l.ItemCode+" ที่เปิดใช้งาน")
		case item.reusable && t.project != nil:
			add(i, "itemCode", "อุปกรณ์หมุนเวียนต้องยกมาที่คลัง HQ แล้วยืมไปไซต์")
		case item.moved:
			add(i, "itemCode", l.ItemCode+" มีความเคลื่อนไหวในคลังนี้แล้ว")
		}
		if !valid.Decimal(l.Qty, 4) || l.Qty.Sign() == 0 {
			add(i, "qty", "จำนวนต้องมากกว่า 0 และมีทศนิยมไม่เกิน 4 ตำแหน่ง")
		}
		if !valid.Decimal(l.Value, 2) {
			add(i, "value", "มูลค่าต้องไม่ติดลบและมีทศนิยมไม่เกิน 2 ตำแหน่ง")
		}
		total = total.Add(l.Value)
	}
	return total
}

// ---- บันทึก

type OpeningInput struct {
	Scope             string          `json:"scope"`
	ProjectID         *uuid.UUID      `json:"projectId"`
	WarehouseID       *uuid.UUID      `json:"warehouseId"`
	AsOf              string          `json:"asOf"`
	TrialBalance      decimal.Decimal `json:"trialBalance"`
	CumulativeBilling decimal.Decimal `json:"cumulativeBilling"`
	RetentionHeld     decimal.Decimal `json:"retentionHeld"`
	AdvanceBalance    decimal.Decimal `json:"advanceBalance"`
	PreviousPOCPct    decimal.Decimal `json:"previousPocPct"`
	Lines             []OpeningLine   `json:"lines"`
	Version           int             `json:"version"`
}

func readOpening(w http.ResponseWriter, r *http.Request) (in OpeningInput, err error) {
	if err = httpx.Decode(w, r, &in); err != nil {
		return in, err
	}
	money := func(d decimal.Decimal) bool { return valid.Decimal(d, 2) }
	const message = "ต้องไม่ติดลบและมีทศนิยมไม่เกิน 2 ตำแหน่ง"
	f := valid.Fields{}
	f.Check(valid.Date(in.AsOf) && in.AsOf <= db.Today(), "asOf", messageNotFuture)
	f.Check(money(in.TrialBalance), "trialBalance", message)
	f.Check(money(in.CumulativeBilling), "cumulativeBilling", message)
	f.Check(money(in.RetentionHeld), "retentionHeld", message)
	f.Check(money(in.AdvanceBalance), "advanceBalance", message)
	f.Check(valid.Decimal(in.PreviousPOCPct, 6) && in.PreviousPOCPct.LessThanOrEqual(hundred), "previousPocPct", "ต้องอยู่ระหว่าง 0 ถึง 100")
	f.Check(len(in.Lines) > 0 && len(in.Lines) <= maxOpeningLines, "lines", "ต้องมี 1 ถึง 5,000 รายการ")
	if in.Scope == scopeStock {
		in.ProjectID, in.CumulativeBilling, in.RetentionHeld, in.AdvanceBalance, in.PreviousPOCPct = nil, decimal.Zero, decimal.Zero, decimal.Zero, decimal.Zero
	} else {
		in.WarehouseID = nil
	}
	return in, f.Err()
}

func checkOpening(ctx context.Context, tx pgx.Tx, in OpeningInput) (t openingTarget, total decimal.Decimal, err error) {
	if t, err = loadTarget(ctx, tx, in.Scope, in.ProjectID, in.WarehouseID); err != nil {
		return t, total, err
	}
	f := valid.Fields{}
	total = t.check(in.Lines, func(line int, field, message string) {
		f.Check(false, fmt.Sprintf("lines.%d.%s", line, field), message)
	})
	return t, total, f.Err()
}

func openingConflict(err error) error {
	switch {
	case db.Violates(err, "opening_balances_project"):
		return httpx.Invalid(map[string]string{"projectId": "โครงการนี้มียอดยกมาแล้ว"})
	case db.Violates(err, "opening_balances_warehouse"):
		return httpx.Invalid(map[string]string{"warehouseId": "คลังนี้มียอดยกมาแล้ว"})
	}
	return err
}

func (s *Service) CreateOpening(w http.ResponseWriter, r *http.Request) error {
	in, err := readOpening(w, r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	return s.create(w, r, in, s.respondOpening, func(tx pgx.Tx, u *auth.User) (id uuid.UUID, err error) {
		_, total, err := checkOpening(ctx, tx, in)
		if err != nil {
			return id, err
		}
		docNo, err := db.NextDocNo(ctx, tx, "OB")
		if err != nil {
			return id, err
		}
		if err := tx.QueryRow(ctx, `
			INSERT INTO finance.opening_balances (doc_no, scope, project_id, warehouse_id, as_of, trial_balance_total, imported_total, lines, cumulative_billing, retention_held, advance_balance, previous_poc_pct, created_by)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13) RETURNING id`,
			docNo, in.Scope, in.ProjectID, in.WarehouseID, in.AsOf, in.TrialBalance, total, in.Lines, in.CumulativeBilling, in.RetentionHeld, in.AdvanceBalance, in.PreviousPOCPct, u.ID).Scan(&id); err != nil {
			return id, openingConflict(err)
		}
		return id, audit.Write(ctx, tx, u.ID, "CREATE", docOpening, id.String(), map[string]any{"doc_no": docNo, "scope": in.Scope, "total": total})
	})
}

type lockedOpening struct {
	header
	OpeningInput
	DocNo string
	Total decimal.Decimal
}

func lockOpening(ctx context.Context, tx pgx.Tx, id uuid.UUID) (o lockedOpening, err error) {
	err = tx.QueryRow(ctx, `
		SELECT created_by, status, version, doc_no, scope, project_id, warehouse_id, as_of::text, trial_balance_total, imported_total, lines, retention_held FROM finance.opening_balances WHERE id = $1 FOR UPDATE`, id).
		Scan(&o.Creator, &o.Status, &o.header.Version, &o.DocNo, &o.Scope, &o.ProjectID, &o.WarehouseID, &o.AsOf, &o.TrialBalance, &o.Total, &o.Lines, &o.RetentionHeld)
	if errors.Is(err, pgx.ErrNoRows) {
		err = httpx.ErrNotFound
	}
	return o, err
}

func (s *Service) UpdateOpening(w http.ResponseWriter, r *http.Request) error {
	in, err := readOpening(w, r)
	if err != nil {
		return err
	}
	ctx := r.Context()
	return s.change(w, r, s.respondOpening, func(tx pgx.Tx, u *auth.User, id uuid.UUID) error {
		o, err := lockOpening(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := o.editable(u, in.Version); err != nil {
			return err
		}
		_, total, err := checkOpening(ctx, tx, in)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE finance.opening_balances SET scope = $2, project_id = $3, warehouse_id = $4, as_of = $5, trial_balance_total = $6, imported_total = $7, lines = $8, cumulative_billing = $9,
			  retention_held = $10, advance_balance = $11, previous_poc_pct = $12, version = version + 1 WHERE id = $1`,
			id, in.Scope, in.ProjectID, in.WarehouseID, in.AsOf, in.TrialBalance, total, in.Lines, in.CumulativeBilling, in.RetentionHeld, in.AdvanceBalance, in.PreviousPOCPct); err != nil {
			return openingConflict(err)
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docOpening, id.String(), map[string]any{"doc_no": o.DocNo, "total": total})
	})
}

func (s *Service) SubmitOpening(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	return s.command(w, r, s.respondOpening, func(tx pgx.Tx, u *auth.User, id uuid.UUID, version int) error {
		o, err := lockOpening(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := o.editable(u, version); err != nil {
			return err
		}
		t, total, err := checkOpening(ctx, tx, o.OpeningInput)
		if err != nil {
			return err
		}
		if !total.Equal(o.TrialBalance) {
			return httpx.NewError(http.StatusUnprocessableEntity, "TRIAL_BALANCE_MISMATCH", "ยอดนำเข้า "+total.StringFixed(2)+" ไม่ตรงกับงบทดลอง "+o.TrialBalance.StringFixed(2)+" ต่าง "+total.Sub(o.TrialBalance).StringFixed(2)+" บาท")
		}
		if _, err := tx.Exec(ctx, `UPDATE finance.opening_balances SET status = 'PENDING_APPROVAL', imported_total = $2, version = version + 1 WHERE id = $1`, id, total); err != nil {
			return err
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docOpening, DocID: id, DocNo: o.DocNo, Title: "ยอดยกมา " + map[string]string{scopeProject: "โครงการ", scopeStock: "คลังสินค้า"}[o.Scope], Variant: o.Scope,
			ProjectID: t.project, Amount: total, RoutedAmount: total, CreatedBy: u.ID})
	})
}

func (s *Service) CancelOpening(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	return s.command(w, r, s.respondOpening, func(tx pgx.Tx, u *auth.User, id uuid.UUID, version int) error {
		o, err := lockOpening(ctx, tx, id)
		if err != nil {
			return err
		}
		if err := o.editable(u, version); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE finance.opening_balances SET status = 'CANCELLED', version = version + 1 WHERE id = $1`, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "CANCEL", docOpening, id.String(), map[string]any{"doc_no": o.DocNo})
	})
}

// onOpeningDecided ลงยอดยกมาเมื่อ Sign-off ครบ แล้วล็อกเอกสารเป็นฐานของ POC และต้นทุนเฉลี่ย
func (s *Service) onOpeningDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, by uuid.UUID) error {
	if outcome == approval.Approved {
		outcome = "LOCKED"
		o, err := lockOpening(ctx, tx, id)
		if err != nil {
			return err
		}
		if o.ProjectID != nil { // กันเอกสารอื่นลงต้นทุนของโครงการระหว่างตรวจ
			if _, err := tx.Exec(ctx, `SELECT 1 FROM cost.project_budgets WHERE project_id = $1 ORDER BY wbs_id FOR UPDATE`, o.ProjectID); err != nil {
				return err
			}
		}
		t, _, err := checkOpening(ctx, tx, o.OpeningInput) // ข้อมูลอาจเปลี่ยนระหว่างรออนุมัติ
		if err != nil {
			return err
		}
		posting, err := finance.PostingDate(ctx, tx, o.AsOf)
		if err != nil {
			return err
		}
		if err := t.post(ctx, tx, o, inventory.Doc{Type: docOpening, ID: id, DocumentDate: o.AsOf, PostingDate: posting, By: by}); err != nil {
			return err
		}
	}
	_, err := tx.Exec(ctx, `UPDATE finance.opening_balances SET status = $2, version = version + 1 WHERE id = $1`, id, outcome)
	return err
}

func (t openingTarget) post(ctx context.Context, tx pgx.Tx, o lockedOpening, doc inventory.Doc) error {
	entries := map[string]cost.Entry{}
	for _, l := range o.Lines {
		if t.project == nil {
			break
		}
		e := entries[l.WBSCode]
		e.Actual, e.Committed, e.Uninstalled = e.Actual.Add(l.Cost), e.Committed.Add(l.Committed), e.Uninstalled.Add(l.Value)
		entries[l.WBSCode] = e
	}
	wbs := make([]string, 0, len(entries))
	for code := range entries {
		wbs = append(wbs, code)
	}
	slices.SortFunc(wbs, func(a, b string) int { return strings.Compare(t.wbs[a].id.String(), t.wbs[b].id.String()) })
	for _, code := range wbs {
		e := entries[code]
		e.ProjectID, e.WBSID, e.Event, e.SourceType, e.SourceID = *t.project, t.wbs[code].id, "OPENING", doc.Type, doc.ID
		e.DocumentDate, e.PostingDate, e.By = doc.DocumentDate, doc.PostingDate, doc.By
		if _, err := cost.Post(ctx, tx, e); err != nil {
			return err
		}
	}
	if t.scope == scopeProject {
		return nil
	}
	keys := make([]inventory.Key, len(o.Lines))
	for i, l := range o.Lines {
		keys[i] = inventory.Key{WarehouseID: t.warehouse, ItemID: t.items[l.ItemCode].id}
		if t.project != nil {
			id := t.wbs[l.WBSCode].id
			keys[i].WBSID = &id
		}
	}
	if err := inventory.Lock(ctx, tx, keys...); err != nil {
		return err
	}
	for i, l := range o.Lines {
		if err := inventory.Receive(ctx, tx, keys[i], "OPENING", l.Qty, l.Value, doc); err != nil {
			return err
		}
	}
	return nil
}

// ---- ไฟล์นำเข้า

type openingColumn struct {
	header  string
	aliases []string
	text    func(l *OpeningLine) *string
	number  func(l *OpeningLine) *decimal.Decimal
	places  int32
}

var (
	columnWBS       = openingColumn{header: "รหัส WBS", aliases: []string{"รหัสwbs", "wbs", "wbscode"}, text: func(l *OpeningLine) *string { return &l.WBSCode }}
	columnItem      = openingColumn{header: "รหัสสินค้า", aliases: []string{"รหัสสินค้า", "itemcode"}, text: func(l *OpeningLine) *string { return &l.ItemCode }}
	columnCost      = openingColumn{header: "ต้นทุนสะสม", aliases: []string{"ต้นทุนสะสม", "cumulativecost"}, number: func(l *OpeningLine) *decimal.Decimal { return &l.Cost }, places: 2}
	columnCommitted = openingColumn{header: "Committed ยกมา", aliases: []string{"committedยกมา", "committed"}, number: func(l *OpeningLine) *decimal.Decimal { return &l.Committed }, places: 2}
	columnQty       = openingColumn{header: "จำนวน", aliases: []string{"จำนวน", "qty", "quantity"}, number: func(l *OpeningLine) *decimal.Decimal { return &l.Qty }, places: 4}
	columnValue     = openingColumn{header: "มูลค่ารวม", aliases: []string{"มูลค่ารวม", "มูลค่า", "value", "amount"}, number: func(l *OpeningLine) *decimal.Decimal { return &l.Value }, places: 2}
)

func (t openingTarget) columns() []openingColumn {
	switch {
	case t.scope == scopeProject:
		return []openingColumn{columnWBS, columnCost, columnCommitted}
	case t.project != nil:
		return []openingColumn{columnWBS, columnItem, columnQty, columnValue}
	}
	return []openingColumn{columnItem, columnQty, columnValue}
}

func (s *Service) queryTarget(r *http.Request) (t openingTarget, err error) {
	q := r.URL.Query()
	read := func(name string) *uuid.UUID {
		id, err := uuid.Parse(q.Get(name))
		if err != nil {
			return nil
		}
		return &id
	}
	err = s.db.InTx(r.Context(), auth.Current(r.Context()).Scope, func(tx pgx.Tx) (err error) {
		t, err = loadTarget(r.Context(), tx, q.Get("scope"), read("projectId"), read("warehouseId"))
		return err
	})
	return t, err
}

// OpeningTemplate คืนไฟล์ Excel ที่มีรหัสของโครงการหรือคลังนั้นให้กรอกยอด
func (s *Service) OpeningTemplate(w http.ResponseWriter, r *http.Request) error {
	t, err := s.queryTarget(r)
	if err != nil {
		return err
	}
	f := excelize.NewFile()
	defer f.Close()
	bold, err := f.NewStyle(&excelize.Style{Font: &excelize.Font{Bold: true}})
	if err != nil {
		return err
	}
	write := func(name string, rows [][]string) error {
		if _, err := f.NewSheet(name); err != nil {
			return err
		}
		for i := range rows {
			if err := f.SetSheetRow(name, fmt.Sprintf("A%d", i+1), &rows[i]); err != nil {
				return err
			}
		}
		return errors.Join(f.SetRowStyle(name, 1, 1, bold), f.SetColWidth(name, "A", "D", 24))
	}
	var headers []string
	for _, c := range t.columns() {
		headers = append(headers, c.header)
	}
	wbs, items := [][]string{{"รหัส", "ชื่อ"}}, [][]string{{"รหัส", "ชื่อ", "หน่วย"}}
	for code, x := range t.wbs {
		wbs = append(wbs, []string{code, x.name})
	}
	for code, x := range t.items {
		if !x.moved && (t.project == nil || !x.reusable) {
			items = append(items, []string{code, x.name, x.unit})
		}
	}
	byCode := func(a, b []string) int { return strings.Compare(a[0], b[0]) }
	slices.SortFunc(wbs[1:], byCode)
	slices.SortFunc(items[1:], byCode)
	const first = "ยอดยกมา"
	if err := errors.Join(f.SetSheetName("Sheet1", first), write(first, [][]string{headers})); err != nil {
		return err
	}
	if t.project != nil {
		if err := write("WBS", wbs); err != nil {
			return err
		}
	}
	if t.scope == scopeStock {
		if err := write("สินค้า", items); err != nil {
			return err
		}
	}
	w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
	w.Header().Set("Content-Disposition", `attachment; filename="opening-balance-template.xlsx"`)
	return f.Write(w)
}

// ParseOpening อ่านไฟล์แล้วคืนรายการให้ตรวจก่อนบันทึก ถ้ามีบรรทัดผิดจะคืนเฉพาะข้อผิดพลาด (FR-5.6)
func (s *Service) ParseOpening(w http.ResponseWriter, r *http.Request) error {
	rows, err := sheet.Read(w, r)
	if err != nil {
		return err
	}
	t, err := s.queryTarget(r)
	if err != nil {
		return err
	}
	lines, problems, err := t.parse(rows)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, map[string]any{"lines": lines, "errors": problems})
}

func (t openingTarget) parse(rows [][]string) ([]OpeningLine, []sheet.FileError, error) {
	columns := t.columns()
	at, start := make([]int, len(columns)), -1
	for i, row := range rows[:min(len(rows), 20)] {
		found := true
		for k, c := range columns {
			at[k] = slices.IndexFunc(row, func(cell string) bool {
				return slices.Contains(c.aliases, strings.ToLower(strings.Join(strings.Fields(cell), "")))
			})
			found = found && at[k] >= 0
		}
		if found {
			start = i + 1
			break
		}
	}
	if start < 0 {
		names := make([]string, len(columns))
		for i, c := range columns {
			names[i] = c.header
		}
		return nil, nil, sheet.BadFile("ไม่พบหัวตาราง ต้องมีคอลัมน์ " + strings.Join(names, ", "))
	}
	lines, numbers, problems := []OpeningLine{}, []int{}, []sheet.FileError{}
	for i, row := range rows[start:] {
		if !slices.ContainsFunc(row, func(cell string) bool { return strings.TrimSpace(cell) != "" }) {
			continue
		}
		var l OpeningLine
		for k, c := range columns {
			cell := ""
			if at[k] < len(row) {
				cell = strings.TrimSpace(row[at[k]])
			}
			if c.text != nil {
				*c.text(&l) = cell
				continue
			}
			d, err := decimal.NewFromString(strings.ReplaceAll(cell, ",", ""))
			if err != nil {
				problems = append(problems, sheet.FileError{Row: start + i + 1, Message: c.header + " ต้องเป็นตัวเลข"})
				continue
			}
			if d.Exponent() >= -30 && d.Exponent() <= 18 { // เลขที่ยาวผิดปกติปล่อยให้ check ปฏิเสธ
				d = d.Round(c.places)
			}
			*c.number(&l) = d
		}
		if lines, numbers = append(lines, l), append(numbers, start+i+1); len(lines) > maxOpeningLines {
			return nil, nil, sheet.BadFile("ไฟล์มีเกิน 5,000 รายการ")
		}
	}
	if len(lines) == 0 {
		return nil, nil, sheet.BadFile("ไม่พบรายการใต้หัวตาราง")
	}
	if len(problems) == 0 {
		t.check(lines, func(line int, _, message string) {
			problems = append(problems, sheet.FileError{Row: numbers[line], Message: message})
		})
	}
	if len(problems) > 0 {
		lines = []OpeningLine{}
	}
	return lines, problems, nil
}
