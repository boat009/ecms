package settings

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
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

// definition บอกวิธีตรวจค่าของพารามิเตอร์ คืนค่าในรูปมาตรฐาน หรือข้อความที่บอกว่าผิดอย่างไร
type definition struct {
	key, name, kind string
	options         []string
	check           func(raw json.RawMessage) (value any, problem string)
}

func wholeNumber(low, high int) func(json.RawMessage) (any, string) {
	return func(raw json.RawMessage) (any, string) {
		var n int
		if json.Unmarshal(raw, &n) != nil || n < low || n > high {
			return nil, fmt.Sprintf("ต้องเป็นจำนวนเต็ม %d ถึง %d", low, high)
		}
		return n, ""
	}
}

func amount(high int64) func(json.RawMessage) (any, string) {
	return func(raw json.RawMessage) (any, string) {
		var d decimal.Decimal
		if json.Unmarshal(raw, &d) != nil || string(raw) == "null" || !valid.Decimal(d, 2) || d.GreaterThan(decimal.NewFromInt(high)) {
			return nil, fmt.Sprintf("ต้องอยู่ระหว่าง 0 ถึง %d และมีทศนิยมไม่เกิน 2 ตำแหน่ง", high)
		}
		return json.Number(d.String()), ""
	}
}

func oneOf(options ...string) func(json.RawMessage) (any, string) {
	return func(raw json.RawMessage) (any, string) {
		var s string
		if json.Unmarshal(raw, &s) != nil || !slices.Contains(options, s) {
			return nil, "เลือกจากรายการที่กำหนด"
		}
		return s, ""
	}
}

var (
	slaDocs    = []string{"SITE_PR", "HQ_PR", "MR", "PETTY_CASH", "PO", "PO_SINGLE_SOURCE", "SUBCON_IPC", "VO", "AP_PAYMENT"}
	eclBuckets = []string{"CURRENT", "D1_30", "D31_60", "D61_90", "OVER_90"}
	// ผู้ตรวจต้องเปิดหน้ารายการผิดปกติและไม่ใช่ผู้ดูแลคลังเอง
	reviewers = []string{"CFO", "INTERNAL_AUDIT", "COST_CONTROL_MANAGER"}
)

func checkSLA(raw json.RawMessage) (any, string) {
	var in map[string][]int
	if json.Unmarshal(raw, &in) != nil || !slices.Equal(slices.Sorted(maps.Keys(in)), slices.Sorted(slices.Values(slaDocs))) {
		return nil, "ต้องกำหนดครบทุกชนิดเอกสาร"
	}
	for _, hours := range in {
		if len(hours) != 2 || hours[0] < 1 || hours[1] <= hours[0] || hours[1] > 720 {
			return nil, "ชั่วโมงเตือนต้องอย่างน้อย 1 และชั่วโมงส่งต่อต้องมากกว่าชั่วโมงเตือน แต่ไม่เกิน 720"
		}
	}
	return in, ""
}

func checkECL(raw json.RawMessage) (any, string) {
	var in map[string]json.RawMessage
	if json.Unmarshal(raw, &in) != nil || !slices.Equal(slices.Sorted(maps.Keys(in)), slices.Sorted(slices.Values(eclBuckets))) {
		return nil, "ต้องกำหนดครบทุกช่วงอายุหนี้"
	}
	out := map[string]any{}
	for bucket, rate := range in {
		v, problem := amount(100)(rate)
		if problem != "" {
			return nil, problem
		}
		out[bucket] = v
	}
	return out, ""
}

// ลำดับในรายการคือลำดับบนหน้าจอ hq_gr_exception_copy_role ไม่อยู่ในนี้ เพราะผู้ตรวจสอบภายในเห็นทุกรายการเสมอ
var definitions = []definition{
	{"anti_split_window_days", "จำนวนวันที่รวมยอดเพื่อกันการแตกใบ", "INTEGER", nil, wholeNumber(1, 90)},
	{"anti_split_mode", "เมื่อพบการแตกใบ", "CHOICE", []string{"AUTO_ESCALATE", "FLAG_AND_ALERT"}, oneOf("AUTO_ESCALATE", "FLAG_AND_ALERT")},
	{"anti_split_po_match", "ใบสั่งซื้อที่นับว่าแตกใบ", "CHOICE", []string{"PROJECT_VENDOR", "VENDOR"}, oneOf("PROJECT_VENDOR", "VENDOR")},
	{"approval_sla_hours", "กำหนดเวลาอนุมัติ", "SLA_HOURS", nil, checkSLA},
	{"reservation_expiry_days", "จำนวนวันที่จองของในคลัง HQ", "INTEGER", nil, wholeNumber(1, 90)},
	{"hq_gr_exception_reviewer_role", "ผู้ตรวจรายการรับของเกินที่คลัง HQ", "CHOICE", reviewers, oneOf(reviewers...)},
	{"match_price_tolerance_pct", "ส่วนต่าง 3-Way Match ที่ยอมรับ (ร้อยละ)", "DECIMAL", nil, amount(100)},
	{"match_price_tolerance_max", "ส่วนต่าง 3-Way Match สูงสุดต่อเอกสาร", "DECIMAL", nil, amount(1_000_000)},
	{"ecl_loss_rates", "อัตราค่าเผื่อหนี้สงสัยจะสูญ (ECL)", "ECL_RATES", nil, checkECL},
}

func find(key string) (definition, bool) {
	i := slices.IndexFunc(definitions, func(d definition) bool { return d.key == key })
	if i < 0 {
		return definition{}, false
	}
	return definitions[i], true
}

type Parameter struct {
	Key         string          `json:"key"`
	Name        string          `json:"name"`
	Kind        string          `json:"kind"`
	Options     []string        `json:"options"`
	Value       json.RawMessage `json:"value"`
	UpdatedAt   time.Time       `json:"updatedAt"`
	UpdatedBy   *string         `json:"updatedBy"`
	ApprovedBy  *string         `json:"approvedBy"`
	PendingID   *uuid.UUID      `json:"pendingId"`
	PendingNo   *string         `json:"pendingNo"`
	PendingFrom *string         `json:"pendingFrom"`
}

func (s *Service) ListParameters(w http.ResponseWriter, r *http.Request) error {
	type row struct {
		Key                   string
		Value                 json.RawMessage
		UpdatedAt             time.Time
		UpdatedBy, ApprovedBy *string
		PendingID             *uuid.UUID
		PendingNo, From       *string
	}
	ctx := r.Context()
	var rows []row
	if err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) (err error) {
		rows, err = db.List[row](ctx, tx, `
			SELECT p.key, p.value, p.updated_at, u.display_name, a.display_name, c.id, c.doc_no, m.display_name
			FROM core.system_control_parameters p LEFT JOIN iam.users u ON u.id = p.updated_by LEFT JOIN iam.users a ON a.id = p.approved_by
			LEFT JOIN core.parameter_changes c ON c.parameter_key = p.key AND c.status = 'PENDING_APPROVAL' LEFT JOIN iam.users m ON m.id = c.created_by`)
		return err
	}); err != nil {
		return err
	}
	out := []Parameter{}
	for _, d := range definitions {
		for _, x := range rows {
			if x.Key == d.key {
				options := d.options
				if options == nil {
					options = []string{}
				}
				out = append(out, Parameter{d.key, d.name, d.kind, options, x.Value, x.UpdatedAt, x.UpdatedBy, x.ApprovedBy, x.PendingID, x.PendingNo, x.From})
			}
		}
	}
	return httpx.JSON(w, http.StatusOK, out)
}

type ParameterChange struct {
	ID        uuid.UUID       `json:"id"`
	DocNo     string          `json:"docNo"`
	Key       string          `json:"key"`
	Kind      string          `json:"kind"`
	Name      string          `json:"name"`
	OldValue  json.RawMessage `json:"oldValue"`
	NewValue  json.RawMessage `json:"newValue"`
	Reason    string          `json:"reason"`
	Status    string          `json:"status"`
	CreatedBy string          `json:"createdBy"`
	CreatedAt time.Time       `json:"createdAt"`
}

// listChanges เติมชื่อและชนิดค่าจาก definitions
func listChanges(ctx context.Context, tx pgx.Tx, where string, args ...any) ([]ParameterChange, error) {
	list, err := db.List[ParameterChange](ctx, tx, changeSQL+where, args...)
	for i := range list {
		d, _ := find(list[i].Key)
		list[i].Kind, list[i].Name = d.kind, d.name
	}
	return list, err
}

const changeSQL = `
	SELECT c.id, c.doc_no, c.parameter_key, '', '', c.old_value, c.new_value, c.reason, c.status, u.display_name, c.created_at
	FROM core.parameter_changes c JOIN iam.users u ON u.id = c.created_by`

func (s *Service) ListParameterChanges(w http.ResponseWriter, r *http.Request) error {
	var out []ParameterChange
	if err := s.db.InTx(r.Context(), db.Scope{}, func(tx pgx.Tx) (err error) {
		out, err = listChanges(r.Context(), tx, ` ORDER BY c.created_at DESC LIMIT 500`)
		return err
	}); err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

func (s *Service) GetParameterChange(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondChange(w, r, http.StatusOK, id)
}

func (s *Service) respondChange(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	var d struct {
		ParameterChange
		Route *approval.RouteView `json:"route"`
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) error {
		list, err := listChanges(ctx, tx, ` WHERE c.id = $1`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return httpx.ErrNotFound
		}
		d.ParameterChange = list[0]
		d.Route, err = approval.LatestRoute(ctx, tx, docParameter, id, u.ID)
		return err
	}); err != nil {
		return err
	}
	return httpx.JSON(w, status, d)
}

// ProposeParameter ส่งค่าใหม่ให้ MD อนุมัติทันที ค่าเดิมยังใช้อยู่จนกว่าจะอนุมัติ
func (s *Service) ProposeParameter(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		Key    string          `json:"key"`
		Value  json.RawMessage `json:"value"`
		Reason string          `json:"reason"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	f := valid.Fields{}
	f.Text(&in.Reason, "reason", "โปรดระบุเหตุผล")
	def, ok := find(in.Key)
	f.Check(ok, "key", "ไม่มีพารามิเตอร์นี้")
	var next []byte
	if ok {
		value, problem := def.check(in.Value)
		f.Check(problem == "", "value", problem)
		next, _ = json.Marshal(value) // ค่ามาจาก check จึงแปลงได้เสมอ
	}
	if err := f.Err(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var id uuid.UUID
	err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (id uuid.UUID, err error) {
			var old json.RawMessage
			if err := tx.QueryRow(ctx, `SELECT value FROM core.system_control_parameters WHERE key = $1 FOR UPDATE`, in.Key).Scan(&old); err != nil {
				return id, err
			}
			current, _ := def.check(old)
			if same, _ := json.Marshal(current); string(same) == string(next) {
				return id, httpx.Invalid(map[string]string{"value": "ค่าใหม่ตรงกับค่าที่ใช้อยู่"})
			}
			docNo, err := db.NextDocNo(ctx, tx, "CP")
			if err != nil {
				return id, err
			}
			err = tx.QueryRow(ctx, `
				INSERT INTO core.parameter_changes (doc_no, parameter_key, old_value, new_value, reason, created_by) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
				docNo, in.Key, old, json.RawMessage(next), in.Reason, u.ID).Scan(&id)
			if db.Violates(err, "parameter_changes_one_open") {
				return id, httpx.NewError(http.StatusConflict, "CHANGE_PENDING", "พารามิเตอร์นี้มีคำขอแก้ไขที่รอ MD อนุมัติอยู่แล้ว")
			}
			if err != nil {
				return id, err
			}
			return id, s.approvals.Submit(ctx, tx, approval.Submission{DocType: docParameter, DocID: id, DocNo: docNo, Title: "แก้พารามิเตอร์ " + def.name, Variant: "ANY", CreatedBy: u.ID})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondChange(w, r, http.StatusCreated, id)
}

func (s *Service) onParameterDecided(ctx context.Context, tx pgx.Tx, id uuid.UUID, outcome string, actor uuid.UUID) error {
	var key string
	var value json.RawMessage
	var by uuid.UUID
	err := tx.QueryRow(ctx, `UPDATE core.parameter_changes SET status = $2 WHERE id = $1 AND status = 'PENDING_APPROVAL' RETURNING parameter_key, new_value, created_by`, id, outcome).Scan(&key, &value, &by)
	if errors.Is(err, pgx.ErrNoRows) {
		return httpx.ErrConflict
	}
	if err != nil || outcome != approval.Approved {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE core.system_control_parameters SET value = $2, updated_by = $3, approved_by = $4, updated_at = now() WHERE key = $1`, key, value, by, actor); err != nil {
		return err
	}
	return audit.Write(ctx, tx, actor, "APPLY", docParameter, id.String(), map[string]any{"key": key, "value": value})
}
