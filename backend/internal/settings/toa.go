package settings

import (
	"cmp"
	"context"
	"encoding/json"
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
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/valid"
)

// ToaRole คือผู้อนุมัติหนึ่งช่อง Destination คือ PM ของโครงการปลายทาง (TOA #28)
type ToaRole struct {
	Role        string `json:"role"`
	Destination bool   `json:"destination"`
}

// Band คือช่วงวงเงินหนึ่งช่วง ต่อจากช่วงก่อนหน้าจนถึง UpTo ค่าว่างคือไม่จำกัด ผู้อนุมัติในขั้นเดียวกันอนุมัติพร้อมกัน
type Band struct {
	Code  string           `json:"code"`
	UpTo  *decimal.Decimal `json:"upTo"`
	Steps [][]ToaRole      `json:"steps"`
}

type Group struct {
	DocType     string `json:"docType"`
	Variant     string `json:"variant"`
	Description string `json:"description"`
	Locked      bool   `json:"locked"`
	Bands       []Band `json:"bands"`
}

func (g Group) key() string { return g.DocType + "/" + g.Variant }

// lockedDoc เส้นทางของการแก้ TOA และพารามิเตอร์เองต้องเป็น MD เสมอ (SRS 4.1 หมายเหตุ 9)
const lockedDoc = docParameter

// docResources คือสิทธิ์อ่านที่ผู้อนุมัติต้องมี มิฉะนั้นจะเปิดเอกสารที่ส่งมาให้ไม่ได้
var docResources = map[string][]string{
	"SITE_PR": {"site_pr"}, "HQ_PR": {"hq_pr"}, "MR": {"stock"}, "PO": {"po"}, "PO_SINGLE_SOURCE": {"po"},
	"SUBCON_CONTRACT": {"subcon_contract"}, "SUBCON_IPC": {"subcon_ipc"}, "BUDGET_TRANSFER": {"budget_transfer"}, "VO": {"vo"}, "UNAPPROVED_VO": {"vo"},
	"REWORK_LOSS": {"vo", "equipment"}, "AP_PAYMENT": {"ap_payment"}, "MATCH_EXCEPTION": {"ap_payment"}, "RETENTION_RELEASE": {"retention"}, "BOQ": {"boq"},
	"VENDOR": {"vendor"}, "REBASELINE": {"timeline"}, "DAILY_REPORT": {"timeline"}, "EAC": {"eac"}, "ONEROUS_PROVISION": {"closing"}, "AR_BILLING": {"ar_billing"},
	"WRITE_OFF": {"stock"}, "WRITE_DOWN": {"stock"}, "CLIENT_CONTRACT": {"contract"}, "PETTY_CASH": {"petty_cash"}, "PERIOD_REOPEN": {"closing"}, "ITEM": {"item"},
	"CONSUMABLE_RETURN": {"stock"}, "SITE_TO_SITE": {"stock"}, "HQ_INVENTORY_BUDGET": {"hq_budget"}, "OPENING_BALANCE": {"opening_balance"},
	"INSPECTION": {"inspection"}, "TIMESHEET": {"timesheet"}, docParameter: {"settings"},
}

// withoutProject คือเอกสารที่ไม่ผูกกับโครงการ จึงไม่มี PM ให้ส่งถึง
var withoutProject = map[string]bool{
	"HQ_PR/IN_BUDGET": true, "HQ_PR/OVER_BUDGET": true, "PO/HQ": true, "PO_SINGLE_SOURCE/HQ": true, "VENDOR/ANY": true, "ITEM/ANY": true, "WRITE_OFF/HQ": true, "WRITE_DOWN/ANY": true,
	"PERIOD_REOPEN/ANY": true, "HQ_INVENTORY_BUDGET/ANY": true, "OPENING_BALANCE/STOCK": true, docParameter + "/ANY": true,
}

const (
	maxBands = 10
	maxSteps = 6
)

func loadGroups(ctx context.Context, tx pgx.Tx, version int) ([]Group, error) {
	type row struct {
		ID                                 int
		Code, DocType, Variant, Desc, Role string
		UpTo                               *decimal.Decimal
		Step                               int
		Destination                        bool
	}
	rows, err := db.List[row](ctx, tx, `
		SELECT r.id, r.code, r.doc_type, r.variant, r.description, s.role_code, r.amount_up_to, s.step_no, s.project_side = 'DESTINATION'
		FROM core.toa_rules r JOIN core.toa_rule_slots s ON s.rule_id = r.id JOIN iam.roles o ON o.code = s.role_code
		WHERE r.version_id = $1
		ORDER BY min(r.id) OVER (PARTITION BY r.doc_type, r.variant), r.amount_over NULLS FIRST, s.step_no, o.tier, s.role_code, s.project_side DESC`, version)
	if err != nil {
		return nil, err
	}
	out := []Group{}
	rule, step := 0, 0
	for _, x := range rows {
		if n := len(out); n == 0 || out[n-1].DocType != x.DocType || out[n-1].Variant != x.Variant {
			out = append(out, Group{x.DocType, x.Variant, x.Desc, x.DocType == lockedDoc, []Band{}})
		}
		g := &out[len(out)-1]
		if x.ID != rule {
			g.Bands = append(g.Bands, Band{x.Code, x.UpTo, [][]ToaRole{}})
			rule, step = x.ID, 0
		}
		b := &g.Bands[len(g.Bands)-1]
		if x.Step != step {
			b.Steps = append(b.Steps, []ToaRole{})
			step = x.Step
		}
		b.Steps[len(b.Steps)-1] = append(b.Steps[len(b.Steps)-1], ToaRole{x.Role, x.Destination})
	}
	return out, nil
}

// changed คืนกลุ่มที่ต่างกัน ทั้งสองชุดมาจากฐานข้อมูลจึงเทียบรูปข้อความได้
func changed(a, b []Group) (out []string) {
	old := map[string]string{}
	for _, g := range a {
		text, _ := json.Marshal(g)
		old[g.key()] = string(text)
	}
	for _, g := range b {
		if text, _ := json.Marshal(g); old[g.key()] != string(text) {
			out = append(out, g.key())
		}
	}
	return out
}

func (b Band) mode() string {
	switch {
	case !slices.ContainsFunc(b.Steps, func(s []ToaRole) bool { return len(s) > 1 }):
		return "SEQUENTIAL"
	case len(b.Steps) == 1:
		return "PARALLEL"
	}
	return "HYBRID"
}

type roleRule struct {
	Name, Tier string
	Reads      []string
}

func loadRoleRules(ctx context.Context, tx pgx.Tx) (map[string]roleRule, error) {
	type row struct {
		Code string
		roleRule
	}
	out := map[string]roleRule{}
	rows, err := tx.Query(ctx, `
		SELECT r.code, r.name_th, r.tier, coalesce(array_agg(p.resource) FILTER (WHERE p.action = 'READ'), '{}') FROM iam.roles r LEFT JOIN iam.role_permissions p ON p.role_code = r.code GROUP BY r.code`)
	if err != nil {
		return nil, err
	}
	var x row
	_, err = pgx.ForEachRow(rows, []any{&x.Code, &x.Name, &x.Tier, &x.Reads}, func() error {
		out[x.Code] = x.roleRule
		x.Reads = nil
		return nil
	})
	return out, err
}

// checkGroup ตรวจกลุ่มที่ i ชื่อช่องของข้อผิดพลาดคือ groups.<i>.<ช่วง>
func (g Group) check(f valid.Fields, i int, roles map[string]roleRule) {
	at := fmt.Sprintf("groups.%d", i)
	f.Check(len(g.Bands) > 0 && len(g.Bands) <= maxBands, at, "ต้องมีช่วงวงเงิน 1 ถึง 10 ช่วง")
	over := decimal.Zero
	for n, b := range g.Bands {
		field := fmt.Sprintf("%s.%d", at, n)
		f.Text(&g.Bands[n].Code, field, "โปรดระบุรหัส")
		f.Check(len(g.Bands[n].Code) <= 20, field, "รหัสยาวเกินไป")
		if last := n == len(g.Bands)-1; last {
			f.Check(b.UpTo == nil, field, "ช่วงสุดท้ายต้องไม่จำกัดวงเงิน เพื่อให้เอกสารทุกยอดมีผู้อนุมัติ")
		} else {
			f.Check(b.UpTo != nil && valid.Decimal(*b.UpTo, 2) && b.UpTo.GreaterThan(over), field, "วงเงินต้องมากกว่าช่วงก่อนหน้า และมีทศนิยมไม่เกิน 2 ตำแหน่ง")
			if b.UpTo != nil {
				over = *b.UpTo
			}
		}
		f.Check(len(b.Steps) > 0 && len(b.Steps) <= maxSteps && !slices.ContainsFunc(b.Steps, func(s []ToaRole) bool { return len(s) == 0 }), field, "ทุกขั้นต้องมีผู้อนุมัติอย่างน้อยหนึ่งคน")
		seen := map[ToaRole]bool{}
		for _, slot := range slices.Concat(b.Steps...) {
			role, known := roles[slot.Role]
			f.Check(known && slices.Contains([]string{"L1", "L2", "L3", "L4"}, role.Tier), field, "เลือกได้เฉพาะบทบาทระดับผู้อนุมัติ")
			f.Check(!seen[slot], field, role.Name+" ซ้ำในช่วงวงเงินเดียวกัน")
			seen[slot] = true
			f.Check(!slices.Contains(approval.Forbidden(g.DocType), slot.Role), field, role.Name+" อนุมัติเอกสารชนิดนี้ไม่ได้ตามกฎ SoD")
			f.Check(!slot.Destination || slot.Role == "PM" && g.DocType == "SITE_TO_SITE", field, "ผู้อนุมัติฝั่งปลายทางใช้ได้กับ PM ของการโอนข้ามไซต์เท่านั้น")
			f.Check(slot.Role != "PM" || !withoutProject[g.key()], field, "เอกสารชนิดนี้ไม่ผูกกับโครงการ จึงไม่มี PM ให้อนุมัติ")
			f.Check(!slices.ContainsFunc(docResources[g.DocType], func(res string) bool { return !slices.Contains(role.Reads, res) }), field, role.Name+" ไม่มีสิทธิ์เปิดดูเอกสารชนิดนี้")
		}
	}
}

func insertGroups(ctx context.Context, tx pgx.Tx, version int, groups []Group) error {
	for _, g := range groups {
		var over *decimal.Decimal
		for _, b := range g.Bands {
			var rule int
			if err := tx.QueryRow(ctx, `
				INSERT INTO core.toa_rules (version_id, code, doc_type, variant, amount_over, amount_up_to, mode, description) VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
				version, b.Code, g.DocType, g.Variant, over, b.UpTo, b.mode(), g.Description).Scan(&rule); err != nil {
				return err
			}
			for n, step := range b.Steps {
				for _, slot := range step {
					side := "SOURCE"
					if slot.Destination {
						side = "DESTINATION"
					}
					if _, err := tx.Exec(ctx, `INSERT INTO core.toa_rule_slots (rule_id, step_no, role_code, project_side) VALUES ($1, $2, $3, $4)`, rule, n+1, slot.Role, side); err != nil {
						return err
					}
				}
			}
			over = b.UpTo
		}
	}
	return nil
}

type ToaVersion struct {
	ID            uuid.UUID `json:"id"`
	DocNo         string    `json:"docNo"`
	Name          string    `json:"name"`
	Reason        string    `json:"reason"`
	Status        string    `json:"status"`
	EffectiveFrom *string   `json:"effectiveFrom"`
	CreatedBy     string    `json:"createdBy"`
	ApprovedBy    *string   `json:"approvedBy"`
	CreatedAt     time.Time `json:"createdAt"`
	Version       int       `json:"version"`
	RowID         int       `json:"-"`
	BaseID        *int      `json:"-"`
	BaseNo        *string   `json:"baseNo"`
}

const toaSQL = `
	SELECT v.doc_id, v.doc_no, v.name, v.reason, v.status, v.effective_from::text, u.display_name, a.display_name, v.created_at, v.version, v.id, v.base_id, b.doc_no
	FROM core.toa_versions v JOIN iam.users u ON u.id = v.created_by LEFT JOIN iam.users a ON a.id = v.approved_by LEFT JOIN core.toa_versions b ON b.id = v.base_id`

func (s *Service) ListToaVersions(w http.ResponseWriter, r *http.Request) error {
	var out []ToaVersion
	if err := s.db.InTx(r.Context(), db.Scope{}, func(tx pgx.Tx) (err error) {
		out, err = db.List[ToaVersion](r.Context(), tx, toaSQL+` ORDER BY v.id DESC LIMIT 200`)
		return err
	}); err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

func (s *Service) GetToaVersion(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondToa(w, r, http.StatusOK, id)
}

func (s *Service) respondToa(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	var d struct {
		ToaVersion
		Groups     []Group             `json:"groups"`
		BaseGroups []Group             `json:"baseGroups"`
		Changed    []string            `json:"changed"`
		CanEdit    bool                `json:"canEdit"`
		Route      *approval.RouteView `json:"route"`
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) error {
		list, err := db.List[ToaVersion](ctx, tx, toaSQL+` WHERE v.doc_id = $1`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return httpx.ErrNotFound
		}
		d.ToaVersion, d.BaseGroups, d.Changed = list[0], []Group{}, []string{}
		d.CanEdit = isAdmin(u) && editable(d.Status)
		if d.Groups, err = loadGroups(ctx, tx, d.RowID); err != nil {
			return err
		}
		if d.BaseID != nil {
			if d.BaseGroups, err = loadGroups(ctx, tx, *d.BaseID); err != nil {
				return err
			}
			d.Changed = append(d.Changed, changed(d.BaseGroups, d.Groups)...)
		}
		d.Route, err = approval.LatestRoute(ctx, tx, docToa, id, u.ID)
		return err
	}); err != nil {
		return err
	}
	return httpx.JSON(w, status, d)
}

func editable(status string) bool { return status == "DRAFT" || status == "RETURNED" }

// CreateToaVersion เริ่มร่างจากตารางที่ใช้อยู่ มีร่างที่ยังไม่จบได้ครั้งละหนึ่งฉบับ เพื่อไม่ให้การแก้ทับกัน
func (s *Service) CreateToaVersion(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var id uuid.UUID
	err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, nil, func() (id uuid.UUID, err error) {
			var base, version int
			if err := tx.QueryRow(ctx, `SELECT id FROM core.toa_versions WHERE status = 'ACTIVE' FOR UPDATE`).Scan(&base); err != nil {
				return id, err
			}
			docNo, err := db.NextDocNo(ctx, tx, "TOA")
			if err != nil {
				return id, err
			}
			err = tx.QueryRow(ctx, `INSERT INTO core.toa_versions (doc_no, name, status, base_id, created_by) VALUES ($1, $1, 'DRAFT', $2, $3) RETURNING id, doc_id`, docNo, base, u.ID).Scan(&version, &id)
			if db.Violates(err, "toa_versions_one_open") {
				return id, httpx.NewError(http.StatusConflict, "DRAFT_EXISTS", "มีร่างตาราง TOA ที่ยังไม่จบอยู่แล้ว โปรดแก้ฉบับนั้นหรือยกเลิกก่อน")
			}
			if err != nil {
				return id, err
			}
			groups, err := loadGroups(ctx, tx, base)
			if err != nil {
				return id, err
			}
			if err := insertGroups(ctx, tx, version, groups); err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docToa, id.String(), map[string]any{"doc_no": docNo})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondToa(w, r, http.StatusCreated, id)
}

// lockToaDraft ล็อกร่างที่ยังแก้ได้
func lockToaDraft(ctx context.Context, tx pgx.Tx, id uuid.UUID, version int) (d ToaVersion, err error) {
	list, err := db.List[ToaVersion](ctx, tx, toaSQL+` WHERE v.doc_id = $1 FOR UPDATE OF v`, id)
	switch {
	case err != nil:
		return d, err
	case len(list) == 0:
		return d, httpx.ErrNotFound
	case !editable(list[0].Status) || list[0].Version != version:
		return d, httpx.ErrConflict
	}
	return list[0], nil
}

func (s *Service) UpdateToaVersion(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Name    string  `json:"name"`
		Reason  string  `json:"reason"`
		Groups  []Group `json:"groups"`
		Version int     `json:"version"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) error {
		d, err := lockToaDraft(ctx, tx, id, in.Version)
		if err != nil {
			return err
		}
		current, err := loadGroups(ctx, tx, d.RowID)
		if err != nil {
			return err
		}
		roles, err := loadRoleRules(ctx, tx)
		if err != nil {
			return err
		}
		f := valid.Fields{}
		f.Text(&in.Name, "name", "โปรดตั้งชื่อฉบับ")
		f.Text(&in.Reason, "reason", "โปรดระบุเหตุผลที่แก้")
		f.Check(len(in.Groups) == len(current), "groups", "ต้องส่งครบทุกชนิดเอกสาร")
		if err := f.Err(); err != nil {
			return err
		}
		// ชนิดเอกสารและคำอธิบายกำหนดโดยระบบ แก้ได้เฉพาะช่วงวงเงินและผู้อนุมัติ
		for i := range current {
			if current[i].key() != in.Groups[i].key() {
				return httpx.Invalid(map[string]string{"groups": "ลำดับหรือชนิดเอกสารไม่ตรงกับระบบ"})
			}
			if current[i].Locked {
				continue
			}
			current[i].Bands = in.Groups[i].Bands
			current[i].check(f, i, roles)
		}
		if err := f.Err(); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM core.toa_rule_slots WHERE rule_id IN (SELECT id FROM core.toa_rules WHERE version_id = $1)`, d.RowID); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM core.toa_rules WHERE version_id = $1`, d.RowID); err != nil {
			return err
		}
		if err := insertGroups(ctx, tx, d.RowID, current); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE core.toa_versions SET name = $2, reason = $3, version = version + 1 WHERE id = $1`, d.RowID, in.Name, in.Reason); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docToa, id.String(), map[string]any{"doc_no": d.DocNo})
	}); err != nil {
		return err
	}
	return s.respondToa(w, r, http.StatusOK, id)
}

func (s *Service) SubmitToaVersion(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) error {
		d, err := lockToaDraft(ctx, tx, id, version)
		if err != nil {
			return err
		}
		base, err := loadGroups(ctx, tx, *d.BaseID)
		if err != nil {
			return err
		}
		next, err := loadGroups(ctx, tx, d.RowID)
		if err != nil {
			return err
		}
		diff := changed(base, next)
		if len(diff) == 0 {
			return httpx.NewError(http.StatusUnprocessableEntity, "NO_CHANGE", "ร่างนี้ยังเหมือนตารางที่ใช้อยู่")
		}
		if _, err := tx.Exec(ctx, `UPDATE core.toa_versions SET status = 'PENDING_APPROVAL', version = version + 1 WHERE id = $1`, d.RowID); err != nil {
			return err
		}
		return s.approvals.Submit(ctx, tx, approval.Submission{DocType: docToa, RuleType: docParameter, DocID: id, DocNo: d.DocNo, Variant: "ANY", CreatedBy: u.ID,
			Title: fmt.Sprintf("แก้ตาราง TOA %d รายการ: %s", len(diff), cmp.Or(d.Reason, d.Name))})
	}); err != nil {
		return err
	}
	return s.respondToa(w, r, http.StatusOK, id)
}

func (s *Service) CancelToaVersion(w http.ResponseWriter, r *http.Request) error {
	id, version, err := httpx.VersionedID(w, r)
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) error {
		d, err := lockToaDraft(ctx, tx, id, version)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE core.toa_versions SET status = 'CANCELLED', version = version + 1 WHERE id = $1`, d.RowID); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "CANCEL", docToa, id.String(), map[string]any{"doc_no": d.DocNo})
	}); err != nil {
		return err
	}
	return s.respondToa(w, r, http.StatusOK, id)
}

// onToaDecided ตารางใหม่ใช้กับเอกสารที่ส่งหลังจากนี้ เอกสารที่รออนุมัติอยู่ยังใช้เส้นทางเดิม
func (s *Service) onToaDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, actor uuid.UUID) error {
	var docNo string
	err := tx.QueryRow(ctx, `SELECT doc_no FROM core.toa_versions WHERE doc_id = $1 AND status = 'PENDING_APPROVAL' FOR UPDATE`, id).Scan(&docNo)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.ErrConflict
	}
	if err != nil {
		return err
	}
	if outcome != approval.Approved {
		_, err := tx.Exec(ctx, `UPDATE core.toa_versions SET status = $2, version = version + 1 WHERE doc_id = $1`, id, outcome)
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE core.toa_versions SET status = 'RETIRED', version = version + 1 WHERE status = 'ACTIVE'`); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE core.toa_versions SET status = 'ACTIVE', effective_from = $2, approved_by = $3, version = version + 1 WHERE doc_id = $1`, id, db.Today(), actor); err != nil {
		return err
	}
	return audit.Write(ctx, tx, actor, "APPLY", docToa, id.String(), map[string]any{"doc_no": docNo})
}
