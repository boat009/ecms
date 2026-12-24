package settings

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/notify"
	"ecms/backend/internal/platform/valid"
)

const (
	docUser    = "USER"
	active     = "ACTIVE"
	suspended  = "SUSPENDED"
	terminated = "TERMINATED"
)

// noTokenRoles อนุมัติบัญชีคู่ค้าหรือส่งออกไฟล์ธนาคารได้ จึงถือ token โอนเงินไม่ได้ (SOD-09)
var noTokenRoles = []string{"CFO", "PROCUREMENT_MANAGER", "ACCOUNTING_MANAGER", "SENIOR_ACCOUNTANT"}

var (
	errToken = httpx.NewError(http.StatusUnprocessableEntity, "SOD_09", "ผู้อนุมัติบัญชีคู่ค้าหรือผู้ส่งออกไฟล์ธนาคาร ถือ token โอนเงินของธนาคารไม่ได้")
	errAdmin = httpx.NewError(http.StatusUnprocessableEntity, "SOD_10", "ผู้ดูแลระบบถือบทบาททางธุรกิจร่วมไม่ได้")
	errSelf  = httpx.NewError(http.StatusForbidden, "OWN_ACCESS", "แก้บัญชีหรือบทบาทของตนเองไม่ได้ โปรดให้ผู้ดูแลระบบคนอื่นทำ")
)

type UserRole struct {
	Code    string `json:"code"`
	Name    string `json:"name"`
	Primary bool   `json:"primary"`
}

type User struct {
	ID             uuid.UUID  `json:"id"`
	EmployeeID     *string    `json:"employeeId"`
	Email          string     `json:"email"`
	Name           string     `json:"name"`
	Status         string     `json:"status"`
	HoldsBankToken bool       `json:"holdsBankToken"`
	SSOLinked      bool       `json:"ssoLinked"`
	Roles          []UserRole `json:"roles"`
	Leads          []string   `json:"leads"`
	LastSeenAt     *time.Time `json:"lastSeenAt"`
	Version        int        `json:"version"`
	SSOSubject     *string    `json:"ssoSubject"`
	IsSelf         bool       `json:"isSelf"`
}

// userSQL รับ $1 ผู้เรียก และ $2 ว่าผู้เรียกเป็นผู้ดูแลระบบ
const userSQL = `
	SELECT u.id, u.employee_id, u.email, u.display_name, u.status, u.holds_bank_token, u.oidc_subject IS NOT NULL,
	  coalesce((SELECT jsonb_agg(jsonb_build_object('code', r.code, 'name', r.name_th, 'primary', ur.is_primary) ORDER BY r.name_th) FROM iam.user_roles ur JOIN iam.roles r ON r.code = ur.role_code WHERE ur.user_id = u.id), '[]'),
	  ARRAY(SELECT p.code FROM project.projects p WHERE u.id IN (p.pm_id, p.senior_pm_id) AND p.status <> 'CLOSED' ORDER BY p.code),
	  (SELECT max(s.last_seen_at) FROM iam.sessions s WHERE s.user_id = u.id), u.version, CASE WHEN $2 THEN u.oidc_subject END, u.id = $1
	FROM iam.users u WHERE NOT u.is_system`

func (s *Service) ListUsers(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var out []User
	if err := s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) (err error) {
		out, err = db.List[User](ctx, tx, userSQL+` ORDER BY u.status = 'ACTIVE' DESC, u.display_name`, u.ID, isAdmin(u))
		return err
	}); err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

func (s *Service) GetUser(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondUser(w, r, http.StatusOK, id)
}

func (s *Service) respondUser(w http.ResponseWriter, r *http.Request, status int, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var list []User
	if err := s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) (err error) {
		list, err = db.List[User](ctx, tx, userSQL+` AND u.id = $3`, u.ID, isAdmin(u), id)
		return err
	}); err != nil {
		return err
	}
	if len(list) == 0 {
		return httpx.ErrNotFound
	}
	return httpx.JSON(w, status, list[0])
}

type UserInput struct {
	EmployeeID     string `json:"employeeId"`
	Email          string `json:"email"`
	Name           string `json:"name"`
	SSOSubject     string `json:"ssoSubject"`
	HoldsBankToken bool   `json:"holdsBankToken"`
	Version        int    `json:"version"`
}

var emailShape = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

func (in *UserInput) check() error {
	f := valid.Fields{}
	in.EmployeeID, in.SSOSubject = strings.TrimSpace(in.EmployeeID), strings.TrimSpace(in.SSOSubject)
	f.Text(&in.Name, "name", "โปรดระบุชื่อ")
	f.Text(&in.Email, "email", "โปรดระบุอีเมล")
	f.Check(emailShape.MatchString(in.Email) && len(in.Email) <= 254, "email", "รูปแบบอีเมลไม่ถูกต้อง")
	f.Check(len(in.EmployeeID) <= 50, "employeeId", "รหัสพนักงานยาวเกิน 50 ตัวอักษร")
	f.Check(len(in.SSOSubject) <= 255, "ssoSubject", "รหัสบัญชี SSO ยาวเกิน 255 ตัวอักษร")
	return f.Err()
}

func duplicateUser(err error) error {
	switch {
	case db.Violates(err, "users_email_key"):
		return httpx.Invalid(map[string]string{"email": "มีผู้ใช้ที่ใช้อีเมลนี้แล้ว"})
	case db.Violates(err, "users_employee_id_key"):
		return httpx.Invalid(map[string]string{"employeeId": "มีผู้ใช้ที่ใช้รหัสพนักงานนี้แล้ว"})
	case db.Violates(err, "users_oidc_subject_key"):
		return httpx.Invalid(map[string]string{"ssoSubject": "มีผู้ใช้ที่ผูกกับบัญชี SSO นี้แล้ว"})
	}
	return err
}

func (s *Service) CreateUser(w http.ResponseWriter, r *http.Request) error {
	var in UserInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.check(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var id uuid.UUID
	err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (id uuid.UUID, err error) {
			if err := tx.QueryRow(ctx, `
				INSERT INTO iam.users (employee_id, email, display_name, oidc_subject, holds_bank_token) VALUES (nullif($1, ''), $2, $3, nullif($4, ''), $5) RETURNING id`,
				in.EmployeeID, in.Email, in.Name, in.SSOSubject, in.HoldsBankToken).Scan(&id); err != nil {
				return id, duplicateUser(err)
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docUser, id.String(), map[string]any{"employee_id": in.EmployeeID, "email": in.Email, "holds_bank_token": in.HoldsBankToken})
		})
		return err
	})
	if err != nil {
		return err
	}
	return s.respondUser(w, r, http.StatusCreated, id)
}

type lockedUser struct {
	Name, Email, Subject, Status string
	Token                        bool
	Roles                        []string
}

// lockUser ล็อกผู้ใช้ที่จะแก้ ผู้ดูแลระบบแก้ของตนเองไม่ได้ จึงไม่มีทางถอนผู้ดูแลระบบคนสุดท้ายออก
func lockUser(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID, version int) (d lockedUser, err error) {
	if id == u.ID {
		return d, errSelf
	}
	var current int
	err = tx.QueryRow(ctx, `SELECT display_name, email, coalesce(oidc_subject, ''), status, holds_bank_token, version FROM iam.users WHERE id = $1 AND NOT is_system FOR UPDATE`, id).
		Scan(&d.Name, &d.Email, &d.Subject, &d.Status, &d.Token, &current)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, httpx.ErrNotFound
	}
	if err != nil {
		return d, err
	}
	if current != version {
		return d, httpx.ErrConflict
	}
	rows, err := tx.Query(ctx, `SELECT role_code FROM iam.user_roles WHERE user_id = $1`, id)
	if err != nil {
		return d, err
	}
	d.Roles, err = pgx.CollectRows(rows, pgx.RowTo[string])
	return d, err
}

func holdsAny(roles, of []string) bool {
	return slices.ContainsFunc(roles, func(r string) bool { return slices.Contains(of, r) })
}

func (s *Service) UpdateUser(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in UserInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.check(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) error {
		d, err := lockUser(ctx, tx, u, id, in.Version)
		if err != nil {
			return err
		}
		if in.HoldsBankToken && holdsAny(d.Roles, noTokenRoles) {
			return errToken
		}
		if _, err := tx.Exec(ctx, `
			UPDATE iam.users SET employee_id = nullif($2, ''), email = $3, display_name = $4, oidc_subject = nullif($5, ''), holds_bank_token = $6, updated_at = now(), version = version + 1 WHERE id = $1`,
			id, in.EmployeeID, in.Email, in.Name, in.SSOSubject, in.HoldsBankToken); err != nil {
			return duplicateUser(err)
		}
		relinked := d.Subject != "" && d.Subject != in.SSOSubject
		if relinked {
			// ผู้ที่ถือบัญชี SSO ใหม่จะได้สิทธิ์ทั้งหมดของผู้ใช้นี้ จึงตัด session เดิมและให้ผู้ตรวจสอบเห็น
			if err := endSessions(ctx, tx, id); err != nil {
				return err
			}
			if err := notify.Role(ctx, tx, "INTERNAL_AUDIT", "SSO_RELINKED", u.Name+" เปลี่ยนบัญชี SSO ของ "+d.Name, "/settings/users/"+id.String()); err != nil {
				return err
			}
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", docUser, id.String(), map[string]any{
			"employee_id": in.EmployeeID, "email": in.Email, "previous_email": d.Email, "name": in.Name, "sso_relinked": relinked, "holds_bank_token": in.HoldsBankToken})
	}); err != nil {
		return err
	}
	return s.respondUser(w, r, http.StatusOK, id)
}

func endSessions(ctx context.Context, tx pgx.Tx, user uuid.UUID) error {
	_, err := tx.Exec(ctx, `UPDATE iam.sessions SET revoked_at = now() WHERE user_id = $1 AND revoked_at IS NULL`, user)
	return err
}

// SetUserRoles กำหนดบทบาททั้งชุด การถอนบทบาทย้ายเอกสารที่รออนุมัติไปหาผู้แทนก่อน ถ้าไม่มีผู้แทนจะถอนไม่ได้
func (s *Service) SetUserRoles(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Roles   []string `json:"roles"`
		Version int      `json:"version"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	slices.Sort(in.Roles)
	in.Roles = slices.Compact(in.Roles)
	ctx, u := r.Context(), auth.Current(r.Context())
	if err := s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		d, err := lockUser(ctx, tx, u, id, in.Version)
		if err != nil {
			return err
		}
		var known int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM iam.roles WHERE code = ANY ($1)`, in.Roles).Scan(&known); err != nil {
			return err
		}
		switch {
		case known != len(in.Roles):
			return httpx.Invalid(map[string]string{"roles": "มีบทบาทที่ระบบไม่รู้จัก"})
		case d.Status == terminated:
			return httpx.NewError(http.StatusUnprocessableEntity, "USER_TERMINATED", "ผู้ใช้พ้นสภาพแล้ว โปรดเปิดบัญชีใหม่ก่อนตั้งบทบาท")
		case slices.Contains(in.Roles, "SYSTEM_ADMIN") && len(in.Roles) > 1:
			return errAdmin
		case d.Token && holdsAny(in.Roles, noTokenRoles):
			return errToken
		}
		var granted, revoked []string
		for _, role := range d.Roles {
			if !slices.Contains(in.Roles, role) {
				revoked = append(revoked, role)
			}
		}
		for _, role := range in.Roles {
			if !slices.Contains(d.Roles, role) {
				granted = append(granted, role)
			}
		}
		if len(granted)+len(revoked) == 0 {
			return nil
		}
		// ถอนก่อนให้ เพราะ SOD-10 ตรวจกับบทบาทที่เหลืออยู่
		for _, role := range revoked {
			if err := revokeRole(ctx, tx, id, role, u.ID); err != nil {
				return err
			}
		}
		// ผู้ถือบทบาทคนแรกเป็นผู้อนุมัติหลักทันที เพื่อไม่ให้เอกสารส่งไม่ได้ ส่วน PM มาจากโครงการ
		if _, err := tx.Exec(ctx, `
			INSERT INTO iam.user_roles (user_id, role_code, is_primary, granted_by)
			SELECT $1, r.code, r.tier IN ('L1','L2','L3','L4') AND r.code <> 'PM' AND NOT EXISTS (SELECT 1 FROM iam.user_roles p WHERE p.role_code = r.code AND p.is_primary), $3
			FROM iam.roles r WHERE r.code = ANY ($2)`, id, granted, u.ID); err != nil {
			if db.Violates(err, "sod_10") {
				return errAdmin
			}
			return err
		}
		if _, err := tx.Exec(ctx, `UPDATE iam.users SET version = version + 1, updated_at = now() WHERE id = $1`, id); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "SET_ROLES", docUser, id.String(), map[string]any{"granted": granted, "revoked": revoked})
	}); err != nil {
		return err
	}
	return s.respondUser(w, r, http.StatusOK, id)
}

func revokeRole(ctx context.Context, tx pgx.Tx, user uuid.UUID, role string, actor uuid.UUID) error {
	var projects []string
	var replaceable bool
	if err := tx.QueryRow(ctx, `
		SELECT ARRAY(SELECT code FROM project.projects WHERE status <> 'CLOSED' AND (pm_id = $1 AND $2 = 'PM' OR senior_pm_id = $1 AND $2 = 'SENIOR_PM') ORDER BY code),
		  EXISTS (SELECT 1 FROM iam.user_roles WHERE user_id = $1 AND role_code = $2 AND is_primary)
		  AND EXISTS (SELECT 1 FROM iam.user_roles o JOIN iam.users u ON u.id = o.user_id AND u.status = 'ACTIVE' WHERE o.role_code = $2 AND o.user_id <> $1)`, user, role).Scan(&projects, &replaceable); err != nil {
		return err
	}
	if len(projects) > 0 {
		return httpx.NewError(http.StatusConflict, "LEADS_PROJECT", "ผู้ใช้ยังดูแลโครงการ "+shortList(projects)+" โปรดให้ PMO เปลี่ยนผู้ดูแลก่อนถอนบทบาท")
	}
	if replaceable {
		return httpx.NewError(http.StatusConflict, "PRIMARY_APPROVER", "ผู้ใช้เป็นผู้อนุมัติหลักของบทบาทนี้ โปรดตั้งผู้อนุมัติหลักคนใหม่ก่อนถอน")
	}
	if _, err := tx.Exec(ctx, `DELETE FROM iam.user_roles WHERE user_id = $1 AND role_code = $2`, user, role); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE project.project_members SET removed_at = now() WHERE user_id = $1 AND role_code = $2 AND removed_at IS NULL`, user, role); err != nil {
		return err
	}
	stuck, err := approval.WithdrawRole(ctx, tx, user, role, actor)
	if err != nil {
		return err
	}
	if len(stuck) > 0 {
		return httpx.NewError(http.StatusConflict, "NO_STAND_IN", "เอกสารที่รออนุมัติไม่มีผู้แทน: "+shortList(stuck)+" โปรดตั้งผู้อนุมัติทดแทนก่อนถอนบทบาท")
	}
	return nil
}

func shortList(items []string) string {
	if len(items) > 5 {
		return fmt.Sprintf("%s และอีก %d รายการ", strings.Join(items[:5], ", "), len(items)-5)
	}
	return strings.Join(items, ", ")
}

// SetUserStatus ระงับมีผลทันทีแม้เอกสารบางฉบับไม่มีผู้แทน เพราะใช้เมื่อเกิดเหตุด้านความปลอดภัยได้
func (s *Service) SetUserStatus(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Status  string `json:"status"`
		Reason  string `json:"reason"`
		Version int    `json:"version"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	f := valid.Fields{}
	f.Text(&in.Reason, "reason", "โปรดระบุเหตุผล")
	f.Check(in.Status == active || in.Status == suspended, "status", "เลือกได้เฉพาะเปิดใช้งานหรือระงับ")
	if err := f.Err(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if err := s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		d, err := lockUser(ctx, tx, u, id, in.Version)
		if err != nil {
			return err
		}
		if d.Status == in.Status || d.Status == terminated && in.Status == suspended {
			return httpx.ErrConflict
		}
		if _, err := tx.Exec(ctx, `UPDATE iam.users SET status = $2, terminated_at = NULL, updated_at = now(), version = version + 1 WHERE id = $1`, id, in.Status); err != nil {
			return err
		}
		var stuck []string
		if in.Status == suspended {
			if err := endSessions(ctx, tx, id); err != nil {
				return err
			}
			if stuck, err = approval.Withdraw(ctx, tx, id, u.ID, "Approver suspended"); err != nil {
				return err
			}
			if len(stuck) > 0 {
				if err := notify.Role(ctx, tx, "SYSTEM_ADMIN", "USER_SUSPENDED", "ระงับ "+d.Name+" แล้ว มีเอกสารรออนุมัติที่ไม่มีผู้แทน: "+shortList(stuck), "/settings/approvers"); err != nil {
					return err
				}
			}
		}
		if d.Status == terminated {
			// พนักงานที่กลับมาต้องตั้งบทบาทใหม่ทั้งหมด (FR-7.3)
			if _, err := tx.Exec(ctx, `DELETE FROM iam.user_roles WHERE user_id = $1`, id); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE project.project_members SET removed_at = now() WHERE user_id = $1 AND removed_at IS NULL`, id); err != nil {
				return err
			}
		}
		return audit.Write(ctx, tx, u.ID, "SET_STATUS", docUser, id.String(), map[string]any{"from": d.Status, "to": in.Status, "reason": in.Reason, "without_stand_in": stuck})
	}); err != nil {
		return err
	}
	return s.respondUser(w, r, http.StatusOK, id)
}

type Role struct {
	Code         string              `json:"code"`
	Name         string              `json:"name"`
	Tier         string              `json:"tier"`
	FunctionLine string              `json:"functionLine"`
	AllProjects  bool                `json:"allProjects"`
	RequiresMFA  bool                `json:"requiresMfa"`
	HidesCost    bool                `json:"hidesCost"`
	Users        int                 `json:"users"`
	Permissions  map[string][]string `json:"permissions"`
}

// ListRoles แสดงตารางสิทธิ์ตาม SRS 4.1 อ่านอย่างเดียว เพราะการแก้ RBAC ต้องผ่าน Change Request ของเอกสาร SRS
func (s *Service) ListRoles(w http.ResponseWriter, r *http.Request) error {
	var out []Role
	if err := s.db.InTx(r.Context(), db.Scope{}, func(tx pgx.Tx) (err error) {
		out, err = db.List[Role](r.Context(), tx, `
			SELECT r.code, r.name_th, r.tier, r.function_line, r.all_projects, r.requires_mfa, r.hides_cost,
			  (SELECT count(*) FROM iam.user_roles ur JOIN iam.users u ON u.id = ur.user_id AND u.status = 'ACTIVE' WHERE ur.role_code = r.code),
			  coalesce((SELECT jsonb_object_agg(p.resource, p.actions) FROM (SELECT resource, jsonb_agg(action ORDER BY action) AS actions FROM iam.role_permissions WHERE role_code = r.code GROUP BY resource) p), '{}')
			FROM iam.roles r ORDER BY array_position(ARRAY['L4','L3','L2','L1','MAKER','READ','SYSTEM'], r.tier), r.name_th`)
		return err
	}); err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}
