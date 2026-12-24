// Package approval คือกลไกอนุมัติกลาง โมดูลเจ้าของเอกสารเรียก Submit ใน transaction ของตัวเอง
// และลงทะเบียน Handler เพื่อรับผลเมื่ออนุมัติครบ ปฏิเสธ หรือส่งกลับ
package approval

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/notify"
)

const (
	Approved = "APPROVED"
	Rejected = "REJECTED"
	Returned = "RETURNED"
)

// บทบาทที่ห้ามเข้ามาแทนในเอกสารบางประเภท แม้จะเป็นผู้อนุมัติทดแทนหรือระดับถัดไป
var forbiddenRoles = map[string][]string{
	"VENDOR":    {"MD"},                // SOD-03
	"WRITE_OFF": {"WAREHOUSE_MANAGER"}, // SOD-12
}

// ผู้ถือ token โอนเงินของธนาคารห้ามอนุมัติเอกสารประเภทนี้ (SOD-09)
var noBankToken = map[string]bool{"VENDOR": true}

// เอกสารที่ผู้อนุมัติต้องระบุเหตุผลแม้อนุมัติ (TOA #20)
var reasonRequired = map[string]bool{"MATCH_EXCEPTION": true}

var (
	errNoRule = httpx.NewError(http.StatusUnprocessableEntity, "NO_TOA_RULE", "ไม่พบเส้นทางอนุมัติในตาราง TOA สำหรับเอกสารนี้")
	errNoOne  = httpx.NewError(http.StatusUnprocessableEntity, "NO_APPROVER", "ไม่มีผู้อนุมัติที่ผ่านกฎ SoD โปรดให้ผู้ดูแลระบบตั้งผู้อนุมัติทดแทน")
	errMFA    = httpx.NewError(http.StatusForbidden, "MFA_REQUIRED", "การอนุมัติระดับ L2 ขึ้นไปต้องยืนยันตัวตนแบบ MFA")
	errToken  = httpx.NewError(http.StatusForbidden, "SOD_09", "ผู้ถือ token โอนเงินของธนาคารอนุมัติบัญชีคู่ค้าไม่ได้")
	errBank   = httpx.NewError(http.StatusForbidden, "SOD_03", "ผู้แก้หรืออนุมัติบัญชีธนาคารของคู่ค้า อนุมัติจ่ายเงินให้คู่ค้ารายนี้ไม่ได้")
	errNotYou = httpx.NewError(http.StatusForbidden, "NOT_YOUR_TURN", "เอกสารนี้ไม่ได้รอการอนุมัติจากคุณ")
)

// Forbidden คืนบทบาทที่ห้ามอนุมัติเอกสารชนิดนี้ตามกฎ SoD ใช้ตรวจตาราง TOA ที่ผู้ดูแลระบบแก้
func Forbidden(docType string) []string { return forbiddenRoles[docType] }

type Submission struct {
	DocType       string
	RuleType      string // ชนิดเอกสารในตาราง TOA เมื่อเอกสารหลายชนิดใช้เส้นทางเดียวกัน ว่างแปลว่าใช้ DocType
	DocID         uuid.UUID
	DocNo         string
	Title         string
	Variant       string
	ProjectID     *uuid.UUID
	DestinationID *uuid.UUID
	Amount        decimal.Decimal
	RoutedAmount  decimal.Decimal // ยอดที่ใช้เลือกเส้นทาง หลังรวมกฎ Anti-Splitting
	Tags          []string
	CreatedBy     uuid.UUID
	Excluded      []uuid.UUID // ผู้ที่ห้ามอนุมัติเอกสารใบนี้ รวมถึงผู้แทนและการส่งต่อ
}

// Handler ปรับสถานะเอกสารต้นทางเมื่อการอนุมัติจบ ทำงานใน transaction เดียวกับการลงมติ
type Handler func(ctx context.Context, tx pgx.Tx, docID uuid.UUID, outcome string, actor uuid.UUID) error

type Service struct {
	db       *db.DB
	handlers map[string]Handler
}

func NewService(d *db.DB) *Service {
	return &Service{db: d, handlers: map[string]Handler{}}
}

func (s *Service) Handle(docType string, h Handler) { s.handlers[docType] = h }

func findRule(ctx context.Context, tx pgx.Tx, docType, variant string, amount decimal.Decimal) (id int, code string, err error) {
	err = tx.QueryRow(ctx, `
		SELECT r.id, r.code FROM core.toa_rules r JOIN core.toa_versions v ON v.id = r.version_id AND v.status = 'ACTIVE'
		WHERE r.doc_type = $1 AND r.variant = $2 AND numrange(r.amount_over, r.amount_up_to, '(]') @> $3::numeric`,
		docType, variant, amount.Abs()).Scan(&id, &code)
	if errors.Is(err, pgx.ErrNoRows) {
		err = errNoRule
	}
	return id, code, err
}

func (s *Service) Submit(ctx context.Context, tx pgx.Tx, in Submission) error {
	if s.handlers[in.DocType] == nil {
		return errors.New("no approval handler registered for " + in.DocType)
	}
	ruleID, code, err := findRule(ctx, tx, cmp.Or(in.RuleType, in.DocType), in.Variant, in.RoutedAmount)
	if err != nil {
		return err
	}
	rows, err := tx.Query(ctx, `
		SELECT step_no, role_code, project_side = 'DESTINATION' FROM core.toa_rule_slots WHERE rule_id = $1 ORDER BY step_no, role_code`, ruleID)
	if err != nil {
		return err
	}
	rule, err := pgx.CollectRows(rows, pgx.RowToStructByPos[RuleSlot])
	if err != nil {
		return err
	}
	dir, err := loadDirectory(ctx, tx, in.ProjectID, in.DestinationID)
	if err != nil {
		return err
	}
	if noBankToken[in.DocType] {
		rows, err := tx.Query(ctx, `SELECT id FROM iam.users WHERE holds_bank_token`)
		if err != nil {
			return err
		}
		holders, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		for _, id := range holders {
			delete(dir.Active, id)
		}
	}
	for _, id := range in.Excluded {
		delete(dir.Active, id)
	}
	slots, err := Route(rule, dir, in.CreatedBy, forbiddenRoles[in.DocType])
	if errors.Is(err, ErrNoApprover) {
		return errNoOne
	}
	if err != nil {
		return err
	}

	if in.Tags == nil {
		in.Tags = []string{}
	}
	if in.Excluded == nil {
		in.Excluded = []uuid.UUID{}
	}
	var requestID uuid.UUID
	err = tx.QueryRow(ctx, `
		INSERT INTO core.approval_requests (doc_type, doc_id, doc_no, round, title, project_id, amount, routed_amount, rule_id, tags, created_by, excluded_users)
		SELECT $1, $2, $3, coalesce(max(round), 0) + 1, $4, $5, $6, $7, $8, $9, $10, $11
		FROM core.approval_requests WHERE doc_type = $1 AND doc_id = $2
		RETURNING id`,
		in.DocType, in.DocID, in.DocNo, in.Title, in.ProjectID, in.Amount, in.RoutedAmount, ruleID, in.Tags, in.CreatedBy, in.Excluded).Scan(&requestID)
	if err != nil {
		return err
	}
	for _, sl := range slots {
		if _, err := tx.Exec(ctx, `
			INSERT INTO core.approval_slots (request_id, step_no, role_code, assigned_to, route_reason, activated_at)
			VALUES ($1, $2, $3, $4, $5, CASE WHEN $2::smallint = 1 THEN now() END)`,
			requestID, sl.Step, sl.Role, sl.UserID, sl.Reason); err != nil {
			return err
		}
	}
	if err := notifyStep(ctx, tx, requestID); err != nil {
		return err
	}
	return audit.Write(ctx, tx, in.CreatedBy, "SUBMIT", in.DocType, in.DocID.String(),
		map[string]any{"doc_no": in.DocNo, "toa": code, "amount": in.Amount, "routed_amount": in.RoutedAmount, "tags": in.Tags})
}

func loadDirectory(ctx context.Context, tx pgx.Tx, projectID, destinationID *uuid.UUID) (Directory, error) {
	d := Directory{Primary: map[string]uuid.UUID{}, ProjectLead: map[string]uuid.UUID{}, Alternates: map[roleUser][]uuid.UUID{},
		NextRole: map[string]string{}, Active: map[uuid.UUID]bool{}}
	var id uuid.UUID
	var code string

	rows, err := tx.Query(ctx, `SELECT id FROM iam.users WHERE status = 'ACTIVE' AND NOT is_system`)
	if err != nil {
		return d, err
	}
	if _, err := pgx.ForEachRow(rows, []any{&id}, func() error { d.Active[id] = true; return nil }); err != nil {
		return d, err
	}
	rows, err = tx.Query(ctx, `SELECT role_code, user_id FROM iam.user_roles WHERE is_primary`)
	if err != nil {
		return d, err
	}
	if _, err := pgx.ForEachRow(rows, []any{&code, &id}, func() error { d.Primary[code] = id; return nil }); err != nil {
		return d, err
	}
	rows, err = tx.Query(ctx, `SELECT code, fallback_role FROM iam.roles WHERE fallback_role IS NOT NULL`)
	if err != nil {
		return d, err
	}
	var next string
	if _, err := pgx.ForEachRow(rows, []any{&code, &next}, func() error { d.NextRole[code] = next; return nil }); err != nil {
		return d, err
	}
	rows, err = tx.Query(ctx, `
		SELECT a.role_code, a.user_id, a.alternate_id FROM iam.approver_alternates a
		JOIN iam.user_roles ur ON ur.user_id = a.alternate_id AND ur.role_code = a.role_code ORDER BY a.priority, a.id`)
	if err != nil {
		return d, err
	}
	var alt uuid.UUID
	if _, err := pgx.ForEachRow(rows, []any{&code, &id, &alt}, func() error {
		k := roleUser{code, id}
		d.Alternates[k] = append(d.Alternates[k], alt)
		return nil
	}); err != nil {
		return d, err
	}

	if projectID != nil {
		var pm, senior *uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT pm_id, senior_pm_id FROM project.projects WHERE id = $1`, projectID).Scan(&pm, &senior); err != nil {
			return d, err
		}
		if pm != nil {
			d.ProjectLead["PM"] = *pm
		}
		if senior != nil {
			d.ProjectLead["SENIOR_PM"] = *senior
		}
	}
	if destinationID != nil {
		var pm *uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT pm_id FROM project.projects WHERE id = $1`, destinationID).Scan(&pm); err != nil {
			return d, err
		}
		if pm != nil {
			d.DestinationPM = *pm
		}
	}
	return d, nil
}

func notifyStep(ctx context.Context, tx pgx.Tx, requestID uuid.UUID) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO core.notifications (user_id, kind, title, link)
		SELECT s.assigned_to, 'APPROVAL_WAITING', 'รออนุมัติ ' || r.doc_no, '/approvals/' || r.id
		FROM core.approval_requests r JOIN core.approval_slots s ON s.request_id = r.id AND s.step_no = r.current_step
		WHERE r.id = $1 AND s.status = 'WAITING'`, requestID)
	return err
}

type Decision struct {
	Decision string `json:"decision"`
	Comment  string `json:"comment"`
}

// Decide ลงมติในช่องของผู้ใช้ หรือในช่องของผู้ที่มอบอำนาจให้ และคืนสถานะล่าสุดของคำขอ
func (s *Service) Decide(ctx context.Context, u *auth.User, requestID uuid.UUID, in Decision) (string, error) {
	if !slices.Contains([]string{Approved, Rejected, Returned}, in.Decision) {
		return "", httpx.Invalid(map[string]string{"decision": "ต้องเป็น APPROVED, REJECTED หรือ RETURNED"})
	}
	if in.Decision != Approved && in.Comment == "" {
		return "", httpx.Invalid(map[string]string{"comment": "โปรดระบุเหตุผล"})
	}

	var status string
	err := s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		var docType, docNo string
		var docID uuid.UUID
		var step int16
		var excluded bool
		err := tx.QueryRow(ctx, `SELECT doc_type, doc_id, doc_no, current_step, status, $2 = ANY (excluded_users) FROM core.approval_requests WHERE id = $1 FOR UPDATE`, requestID, u.ID).
			Scan(&docType, &docID, &docNo, &step, &status, &excluded)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		}
		if err != nil {
			return err
		}
		if status != "PENDING" {
			return httpx.ErrConflict
		}

		var slotID, assigned uuid.UUID
		var delegation *uuid.UUID
		var mfa bool
		err = tx.QueryRow(ctx, `
			SELECT s.id, s.assigned_to, d.id, r.requires_mfa
			FROM core.approval_slots s
			JOIN iam.roles r ON r.code = s.role_code
			LEFT JOIN iam.delegations d ON d.from_user = s.assigned_to AND d.to_user = $3 AND d.role_code = s.role_code
			  AND d.revoked_at IS NULL AND now() BETWEEN d.valid_from AND d.valid_until
			WHERE s.request_id = $1 AND s.step_no = $2 AND s.status = 'WAITING' AND (s.assigned_to = $3 OR d.id IS NOT NULL)
			ORDER BY s.assigned_to = $3 DESC, d.id LIMIT 1`, requestID, step, u.ID).Scan(&slotID, &assigned, &delegation, &mfa)
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotYou
		}
		if err != nil {
			return err
		}
		if mfa && !u.MFA {
			return errMFA
		}
		if excluded {
			return errBank
		}
		if in.Decision == Approved && in.Comment == "" && reasonRequired[docType] {
			return httpx.Invalid(map[string]string{"comment": "โปรดระบุเหตุผลที่อนุมัติ"})
		}
		if noBankToken[docType] {
			var holds bool
			if err := tx.QueryRow(ctx, `SELECT holds_bank_token FROM iam.users WHERE id = $1`, u.ID).Scan(&holds); err != nil {
				return err
			}
			if holds {
				return errToken
			}
		}
		if assigned == u.ID {
			delegation = nil
		} else {
			var elsewhere bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM core.approval_slots WHERE request_id = $1 AND $2 IN (assigned_to, decided_by))`,
				requestID, u.ID).Scan(&elsewhere); err != nil {
				return err
			}
			if elsewhere {
				return httpx.NewError(http.StatusForbidden, "DISTINCT_APPROVER", "คุณเป็นผู้อนุมัติช่องอื่นของเอกสารนี้แล้ว จึงใช้สิทธิ์แทนไม่ได้")
			}
		}

		if _, err := tx.Exec(ctx, `
			UPDATE core.approval_slots SET status = $2, decided_by = $3, delegation_id = $4, comment = nullif($5, ''), decided_at = now() WHERE id = $1`,
			slotID, in.Decision, u.ID, delegation, in.Comment); err != nil {
			if db.Violates(err, "sod_00") {
				return httpx.NewError(http.StatusForbidden, "SOD_00", "ผู้สร้างเอกสารอนุมัติเอกสารของตนเองไม่ได้")
			}
			return err
		}
		if err := audit.Write(ctx, tx, u.ID, in.Decision, docType, docID.String(),
			map[string]any{"doc_no": docNo, "step": step, "comment": in.Comment, "delegation_id": delegation}); err != nil {
			return err
		}

		status, err = advance(ctx, tx, requestID, step, in.Decision)
		if err != nil || status == "PENDING" {
			return err
		}
		return s.handlers[docType](ctx, tx, docID, status, u.ID)
	})
	return status, err
}

func advance(ctx context.Context, tx pgx.Tx, requestID uuid.UUID, step int16, decision string) (string, error) {
	if decision != Approved {
		if _, err := tx.Exec(ctx, `UPDATE core.approval_slots SET status = 'CANCELLED' WHERE request_id = $1 AND status = 'WAITING'`, requestID); err != nil {
			return "", err
		}
		return decision, finish(ctx, tx, requestID, decision)
	}

	var waiting int
	var next *int16
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FILTER (WHERE step_no = $2 AND status = 'WAITING'), min(step_no) FILTER (WHERE step_no > $2)
		FROM core.approval_slots WHERE request_id = $1`, requestID, step).Scan(&waiting, &next); err != nil {
		return "", err
	}
	if waiting > 0 {
		return "PENDING", nil
	}
	if next == nil {
		return Approved, finish(ctx, tx, requestID, Approved)
	}
	if _, err := tx.Exec(ctx, `UPDATE core.approval_requests SET current_step = $2 WHERE id = $1`, requestID, *next); err != nil {
		return "", err
	}
	if _, err := tx.Exec(ctx, `UPDATE core.approval_slots SET activated_at = now() WHERE request_id = $1 AND step_no = $2`, requestID, *next); err != nil {
		return "", err
	}
	return "PENDING", notifyStep(ctx, tx, requestID)
}

func finish(ctx context.Context, tx pgx.Tx, requestID uuid.UUID, status string) error {
	_, err := tx.Exec(ctx, `UPDATE core.approval_requests SET status = $2, completed_at = now() WHERE id = $1`, requestID, status)
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO core.notifications (user_id, kind, title, link)
		SELECT created_by, 'APPROVAL_' || status, CASE status WHEN 'APPROVED' THEN 'อนุมัติแล้ว ' WHEN 'REJECTED' THEN 'ไม่อนุมัติ ' ELSE 'ส่งกลับแก้ไข ' END || doc_no, '/approvals/' || id
		FROM core.approval_requests WHERE id = $1`, requestID)
	return err
}

// Reassign ย้ายช่องที่ยังไม่ลงมติของโครงการไปให้ PM หรือ Senior PM คนใหม่ เพราะคนเดิมเปิดเอกสารของโครงการไม่ได้แล้ว
// ช่องที่คนใหม่เป็นผู้สร้างเอกสารหรือเป็นผู้อนุมัติช่องอื่นอยู่แล้วจะอยู่กับคนเดิม เพื่อไม่ให้ผิดกฎ SoD
func Reassign(ctx context.Context, tx pgx.Tx, projectID uuid.UUID, role string, from, to uuid.UUID) error {
	_, err := tx.Exec(ctx, `
		WITH moved AS (
		  UPDATE core.approval_slots s SET assigned_to = $4, reminded_at = NULL
		  FROM core.approval_requests r
		  WHERE r.id = s.request_id AND r.status = 'PENDING' AND r.project_id = $1 AND s.role_code = $2 AND s.assigned_to = $3 AND s.status = 'WAITING'
		    AND r.created_by <> $4 AND NOT EXISTS (SELECT 1 FROM core.approval_slots x WHERE x.request_id = r.id AND $4 IN (x.assigned_to, x.decided_by))
		  RETURNING r.id, r.doc_no, s.step_no = r.current_step AS is_current)
		INSERT INTO core.notifications (user_id, kind, title, link)
		SELECT $4, 'APPROVAL_WAITING', 'รออนุมัติ ' || doc_no, '/approvals/' || id FROM moved WHERE is_current`, projectID, role, from, to)
	return err
}

// standIn หาผู้ที่รับช่องแทนได้: ผู้รับมอบอำนาจ ผู้อนุมัติทดแทน ผู้อนุมัติหลักคนปัจจุบันเมื่อคนเดิมพ้นหน้าที่แล้ว แล้วจึงระดับถัดไปในสายงานเดียวกัน
// คืน pgx.ErrNoRows เมื่อไม่มีใครผ่านกฎ SoD
func standIn(ctx context.Context, tx pgx.Tx, request, assigned uuid.UUID, role string) (to uuid.UUID, err error) {
	err = tx.QueryRow(ctx, `
		WITH candidate AS (
		  SELECT d.to_user AS id, 1 AS rank, 1 AS priority FROM iam.delegations d
		  WHERE d.from_user = $2 AND d.role_code = $3 AND d.revoked_at IS NULL AND now() BETWEEN d.valid_from AND d.valid_until
		  UNION ALL
		  SELECT a.alternate_id, 2, a.priority FROM iam.approver_alternates a WHERE a.user_id = $2 AND a.role_code = $3
		  UNION ALL
		  SELECT ur.user_id, 3, 1 FROM iam.user_roles ur WHERE ur.role_code = $3 AND ur.is_primary AND NOT EXISTS (
		    SELECT 1 FROM iam.user_roles o JOIN iam.users u ON u.id = o.user_id AND u.status = 'ACTIVE' WHERE o.user_id = $2 AND o.role_code = $3)
		  UNION ALL
		  SELECT ur.user_id, 4, 1 FROM iam.roles r JOIN iam.roles boss ON boss.code = r.fallback_role AND boss.function_line = r.function_line
		  JOIN iam.user_roles ur ON ur.role_code = boss.code AND ur.is_primary WHERE r.code = $3)
		SELECT c.id FROM candidate c JOIN iam.users u ON u.id = c.id AND u.status = 'ACTIVE'
		JOIN core.approval_requests r ON r.id = $1 AND r.created_by <> c.id AND c.id <> ALL (r.excluded_users)
		WHERE NOT EXISTS (SELECT 1 FROM core.approval_slots x WHERE x.request_id = $1 AND c.id IN (x.assigned_to, x.decided_by))
		ORDER BY c.rank, c.priority, c.id LIMIT 1`, request, assigned, role).Scan(&to)
	return to, err
}

// Withdraw ยกเลิกสิทธิ์อนุมัติทั้งหมดของผู้ที่พ้นสภาพหรือถูกระงับ (FR-7.3) ช่องที่รออยู่ย้ายไปหาผู้แทน
// คืนเลขที่เอกสารที่ไม่มีผู้แทน ซึ่งผู้ดูแลระบบต้องตั้งผู้อนุมัติคนใหม่
func Withdraw(ctx context.Context, tx pgx.Tx, user, actor uuid.UUID, reason string) (stuck []string, err error) {
	if stuck, err = moveSlots(ctx, tx, `s.assigned_to = $1`, user, actor, reason); err != nil {
		return nil, err
	}
	// ลบหลังหาผู้แทนแล้ว เพราะผู้แทนมาจากสองตารางนี้
	if _, err := tx.Exec(ctx, `UPDATE iam.delegations SET revoked_at = now() WHERE $1 IN (from_user, to_user) AND revoked_at IS NULL`, user); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `DELETE FROM iam.approver_alternates WHERE $1 IN (user_id, alternate_id)`, user)
	return stuck, err
}

// WithdrawRole ทำแบบเดียวกันเมื่อถอนบทบาทเดียว ผู้เรียกต้องลบบทบาทออกจาก iam.user_roles ก่อน
// ช่องที่ได้มาแทนผู้อื่นจะย้ายด้วยเมื่อไม่ได้ถือบทบาทของช่องนั้นเอง เพราะสิทธิ์แทนอาจมาจากบทบาทที่ถอน
func WithdrawRole(ctx context.Context, tx pgx.Tx, user uuid.UUID, role string, actor uuid.UUID) (stuck []string, err error) {
	if stuck, err = moveSlots(ctx, tx, `s.assigned_to = $1 AND (s.role_code = $2 OR s.route_reason <> 'PRIMARY')
		AND NOT EXISTS (SELECT 1 FROM iam.user_roles o WHERE o.user_id = $1 AND o.role_code = s.role_code)`, user, actor, "Role revoked", role); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE iam.delegations d SET revoked_at = now() FROM iam.roles r
		WHERE r.code = d.role_code AND d.revoked_at IS NULL AND d.valid_until > now() AND (d.from_user = $1 AND d.role_code = $2 OR d.to_user = $1 AND NOT EXISTS (
		  SELECT 1 FROM iam.user_roles ur JOIN iam.roles h ON h.code = ur.role_code
		  WHERE ur.user_id = $1 AND h.function_line = r.function_line AND h.tier IN ('L1','L2','L3','L4') AND h.tier >= r.tier))`, user, role); err != nil {
		return nil, err
	}
	_, err = tx.Exec(ctx, `DELETE FROM iam.approver_alternates WHERE role_code = $2 AND $1 IN (user_id, alternate_id)`, user, role)
	return stuck, err
}

// Rescue หาผู้อนุมัติใหม่ให้ช่องของบทบาทนี้ที่ค้างอยู่กับผู้ที่ใช้งานระบบไม่ได้แล้ว เรียกหลังตั้งผู้อนุมัติหลักหรือผู้อนุมัติทดแทน
func Rescue(ctx context.Context, tx pgx.Tx, role string, actor uuid.UUID) (stuck []string, err error) {
	return moveSlots(ctx, tx, `s.role_code = $1 AND EXISTS (SELECT 1 FROM iam.users u WHERE u.id = s.assigned_to AND u.status <> 'ACTIVE')`, role, actor, "Approver replaced")
}

// moveSlots ย้ายช่องที่ยังไม่ลงมติซึ่งตรงกับเงื่อนไขไปหาผู้แทน คืนเลขที่เอกสารที่ไม่มีผู้แทน
func moveSlots(ctx context.Context, tx pgx.Tx, where string, subject any, actor uuid.UUID, reason string, args ...any) (stuck []string, err error) {
	type slot struct {
		ID, Request, From uuid.UUID
		Role              string
		DocNo             string
		DocType, Doc      string
		Current           bool
	}
	slots, err := db.List[slot](ctx, tx, `
		SELECT s.id, r.id, s.assigned_to, s.role_code, r.doc_no, r.doc_type, r.doc_id::text, s.step_no = r.current_step
		FROM core.approval_slots s JOIN core.approval_requests r ON r.id = s.request_id AND r.status = 'PENDING'
		WHERE s.status = 'WAITING' AND `+where+` ORDER BY r.doc_no, s.step_no FOR UPDATE OF r, s`, append([]any{subject}, args...)...)
	if err != nil {
		return nil, err
	}
	for _, x := range slots {
		to, err := standIn(ctx, tx, x.Request, x.From, x.Role)
		if errors.Is(err, pgx.ErrNoRows) {
			stuck = append(stuck, x.DocNo)
			continue
		}
		if err != nil {
			return nil, err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE core.approval_slots SET assigned_to = $2, route_reason = 'ALTERNATE', reminded_at = NULL, activated_at = CASE WHEN activated_at IS NOT NULL THEN now() END WHERE id = $1`, x.ID, to); err != nil {
			return nil, err
		}
		if err := audit.Write(ctx, tx, actor, "REASSIGN", x.DocType, x.Doc, map[string]any{"reason": reason, "from": x.From, "to": to}); err != nil {
			return nil, err
		}
		if x.Current {
			if err := notify.User(ctx, tx, to, "APPROVAL_WAITING", "รออนุมัติ "+x.DocNo, "/approvals/"+x.Request.String()); err != nil {
				return nil, err
			}
		}
	}
	return stuck, nil
}

// ProcessSLA เตือน และส่งต่อช่องที่ค้างเกินกำหนดให้ผู้แทนในสายงานเดียวกัน (SRS 6.2 ข้อ 5) คืนจำนวนช่องที่ส่งต่อ
func (s *Service) ProcessSLA(ctx context.Context) (int, error) {
	escalated := 0
	err := s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `
			WITH due AS (
			  UPDATE core.approval_slots s SET reminded_at = now()
			  FROM core.approval_requests r, core.system_control_parameters p
			  WHERE r.id = s.request_id AND r.status = 'PENDING' AND s.step_no = r.current_step AND s.status = 'WAITING' AND s.reminded_at IS NULL
			    AND p.key = 'approval_sla_hours' AND s.activated_at < now() - make_interval(hours => (p.value -> r.doc_type ->> 0)::int)
			  RETURNING s.assigned_to, r.id, r.doc_no)
			INSERT INTO core.notifications (user_id, kind, title, link)
			SELECT assigned_to, 'APPROVAL_REMINDER', 'ใกล้เกินกำหนดอนุมัติ ' || doc_no, '/approvals/' || id FROM due`); err != nil {
			return err
		}

		type overdue struct {
			SlotID, RequestID, Assigned uuid.UUID
			Role                        string
			DocType, DocID              string
		}
		rows, err := tx.Query(ctx, `
			SELECT s.id, r.id, s.assigned_to, s.role_code, r.doc_type, r.doc_id::text
			FROM core.approval_slots s
			JOIN core.approval_requests r ON r.id = s.request_id AND r.status = 'PENDING' AND s.step_no = r.current_step
			JOIN core.system_control_parameters p ON p.key = 'approval_sla_hours'
			WHERE s.status = 'WAITING' AND s.route_reason <> 'SLA_ESCALATED'
			  AND s.activated_at < now() - make_interval(hours => (p.value -> r.doc_type ->> 1)::int)
			FOR UPDATE OF r, s SKIP LOCKED`)
		if err != nil {
			return err
		}
		list, err := pgx.CollectRows(rows, pgx.RowToStructByPos[overdue])
		if err != nil {
			return err
		}
		for _, o := range list {
			to, err := standIn(ctx, tx, o.RequestID, o.Assigned, o.Role)
			if errors.Is(err, pgx.ErrNoRows) {
				continue // ไม่มีผู้แทนในสายงาน ช่องจึงอยู่กับผู้อนุมัติเดิม
			}
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `
				UPDATE core.approval_slots SET assigned_to = $2, route_reason = 'SLA_ESCALATED', activated_at = now(), reminded_at = NULL WHERE id = $1`, o.SlotID, to); err != nil {
				return err
			}
			if err := audit.Write(ctx, tx, audit.SystemUser, "ESCALATE", o.DocType, o.DocID,
				map[string]any{"reason": "Escalated due to SLA breach", "from": o.Assigned, "to": to}); err != nil {
				return err
			}
			if err := notifyStep(ctx, tx, o.RequestID); err != nil {
				return err
			}
			escalated++
		}
		return nil
	})
	return escalated, err
}

// ---- อ่านข้อมูล

type InboxItem struct {
	ID          uuid.UUID        `json:"id"`
	DocID       uuid.UUID        `json:"docId"`
	DocType     string           `json:"docType"`
	DocNo       string           `json:"docNo"`
	Title       string           `json:"title"`
	Project     *string          `json:"project"`
	Amount      *decimal.Decimal `json:"amount"`
	Tags        []string         `json:"tags"`
	Requester   string           `json:"requester"`
	ToaCode     string           `json:"toaCode"`
	OnBehalfOf  *string          `json:"onBehalfOf"`
	WaitingFrom time.Time        `json:"waitingFrom"`
}

func (s *Service) Inbox(w http.ResponseWriter, r *http.Request) error {
	u := auth.Current(r.Context())
	items := []InboxItem{}
	err := s.db.InTx(r.Context(), db.SystemScope, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT DISTINCT ON (s.activated_at, r.id) r.id, r.doc_id, r.doc_type, r.doc_no, r.title, p.code || ' ' || p.name, r.amount, r.tags, c.display_name, t.code,
			       CASE WHEN s.assigned_to <> $1 THEN a.display_name END, s.activated_at
			FROM core.approval_slots s
			JOIN core.approval_requests r ON r.id = s.request_id AND r.status = 'PENDING' AND r.current_step = s.step_no
			JOIN core.toa_rules t ON t.id = r.rule_id
			JOIN iam.users c ON c.id = r.created_by JOIN iam.users a ON a.id = s.assigned_to
			LEFT JOIN project.projects p ON p.id = r.project_id
			WHERE s.status = 'WAITING' AND r.created_by <> $1 AND (s.assigned_to = $1 OR EXISTS (
			  SELECT 1 FROM iam.delegations d WHERE d.from_user = s.assigned_to AND d.to_user = $1 AND d.role_code = s.role_code
			    AND d.revoked_at IS NULL AND now() BETWEEN d.valid_from AND d.valid_until))
			ORDER BY s.activated_at, r.id, s.assigned_to = $1 DESC`, u.ID)
		if err != nil {
			return err
		}
		items, err = pgx.AppendRows(items, rows, pgx.RowToStructByPos[InboxItem])
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, items)
}

type SlotView struct {
	Step      int16      `json:"step"`
	Role      string     `json:"role"`
	Approver  string     `json:"approver"`
	Reason    string     `json:"routeReason"`
	Status    string     `json:"status"`
	DecidedBy *string    `json:"decidedBy"`
	Comment   *string    `json:"comment"`
	DecidedAt *time.Time `json:"decidedAt"`
}

type RouteView struct {
	ID          uuid.UUID  `json:"id"`
	ToaCode     string     `json:"toaCode"`
	Round       int        `json:"round"`
	Status      string     `json:"status"`
	CurrentStep int16      `json:"currentStep"`
	Tags        []string   `json:"tags"`
	CanDecide   bool       `json:"canDecide"`
	Slots       []SlotView `json:"slots"`
}

// LatestRoute คืนเส้นทางอนุมัติรอบล่าสุดของเอกสาร หรือ nil เมื่อยังไม่เคยส่ง ผู้เรียกต้องตรวจสิทธิ์ดูเอกสารแล้ว
func LatestRoute(ctx context.Context, tx pgx.Tx, docType string, docID, viewer uuid.UUID) (*RouteView, error) {
	v := &RouteView{}
	err := tx.QueryRow(ctx, `
		SELECT r.id, t.code, r.round, r.status, r.current_step, r.tags, r.status = 'PENDING' AND r.created_by <> $3 AND EXISTS (
		  SELECT 1 FROM core.approval_slots s WHERE s.request_id = r.id AND s.step_no = r.current_step AND s.status = 'WAITING' AND (s.assigned_to = $3 OR EXISTS (
		    SELECT 1 FROM iam.delegations d WHERE d.from_user = s.assigned_to AND d.to_user = $3 AND d.role_code = s.role_code
		      AND d.revoked_at IS NULL AND now() BETWEEN d.valid_from AND d.valid_until)))
		FROM core.approval_requests r JOIN core.toa_rules t ON t.id = r.rule_id
		WHERE r.doc_type = $1 AND r.doc_id = $2 ORDER BY r.round DESC LIMIT 1`, docType, docID, viewer).
		Scan(&v.ID, &v.ToaCode, &v.Round, &v.Status, &v.CurrentStep, &v.Tags, &v.CanDecide)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(ctx, `
		SELECT s.step_no, ro.name_th, a.display_name, s.route_reason, s.status, d.display_name, s.comment, s.decided_at
		FROM core.approval_slots s JOIN iam.roles ro ON ro.code = s.role_code JOIN iam.users a ON a.id = s.assigned_to
		LEFT JOIN iam.users d ON d.id = s.decided_by WHERE s.request_id = $1 ORDER BY s.step_no, s.role_code`, v.ID)
	if err != nil {
		return nil, err
	}
	v.Slots, err = pgx.CollectRows(rows, pgx.RowToStructByPos[SlotView])
	return v, err
}

func (s *Service) PostDecision(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in Decision
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	status, err := s.Decide(r.Context(), auth.Current(r.Context()), id, in)
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, map[string]string{"status": status})
}
