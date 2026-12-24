package settings

import (
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/notify"
	"ecms/backend/internal/platform/valid"
)

const docDelegation = "DELEGATION"

type Delegation struct {
	ID         uuid.UUID `json:"id"`
	RoleName   string    `json:"roleName"`
	FromName   string    `json:"fromName"`
	ToName     string    `json:"toName"`
	ValidFrom  time.Time `json:"validFrom"`
	ValidUntil time.Time `json:"validUntil"`
	Reason     string    `json:"reason"`
	Status     string    `json:"status"`
	Used       int       `json:"used"`
	CanRevoke  bool      `json:"canRevoke"`
}

// ผู้มอบและผู้รับเห็นของตนเอง ผู้ที่ดูหน้าตั้งค่าได้เห็นทั้งหมด ($2) เจ้าของสิทธิ์และผู้ดูแลระบบ ($3) ยกเลิกได้
const delegationSQL = `
	SELECT * FROM (
	  SELECT d.id, r.name_th, f.display_name, t.display_name, d.valid_from, d.valid_until, d.reason,
	    CASE WHEN d.revoked_at IS NOT NULL THEN 'REVOKED' WHEN now() > d.valid_until THEN 'EXPIRED' WHEN now() < d.valid_from THEN 'SCHEDULED' ELSE 'ACTIVE' END AS status,
	    (SELECT count(*) FROM core.approval_slots s WHERE s.delegation_id = d.id),
	    d.revoked_at IS NULL AND now() <= d.valid_until AND (d.from_user = $1 OR $3)
	  FROM iam.delegations d JOIN iam.roles r ON r.code = d.role_code JOIN iam.users f ON f.id = d.from_user JOIN iam.users t ON t.id = d.to_user
	  WHERE $2 OR $1 IN (d.from_user, d.to_user)) x
	ORDER BY status IN ('ACTIVE','SCHEDULED') DESC, valid_from DESC LIMIT 500`

func (s *Service) ListDelegations(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var out []Delegation
	if err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) (err error) {
		out, err = db.List[Delegation](ctx, tx, delegationSQL, u.ID, u.Can("settings", "READ"), u.Can("delegation", "UPDATE"))
		return err
	}); err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

type Delegate struct {
	UserID uuid.UUID `json:"userId"`
	Name   string    `json:"name"`
	Role   string    `json:"role"`
}

type DelegableRole struct {
	RoleCode  string     `json:"roleCode"`
	RoleName  string     `json:"roleName"`
	Delegates []Delegate `json:"delegates"`
}

// DelegationOptions คืนบทบาทของผู้เรียกพร้อมผู้ที่รับมอบได้: สายงานเดียวกัน ระดับเท่ากันหรือสูงกว่า (SRS 6.2 ข้อ 4)
func (s *Service) DelegationOptions(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var out []DelegableRole
	if err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) (err error) {
		out, err = db.List[DelegableRole](ctx, tx, `
			SELECT r.code, r.name_th, coalesce((
			  SELECT jsonb_agg(jsonb_build_object('userId', c.id, 'name', c.display_name, 'role', c.role) ORDER BY c.display_name) FROM (
			    SELECT DISTINCT ON (t.id) t.id, t.display_name, h.name_th AS role FROM iam.roles h JOIN iam.user_roles ur ON ur.role_code = h.code JOIN iam.users t ON t.id = ur.user_id AND t.status = 'ACTIVE'
			    WHERE h.function_line = r.function_line AND h.tier IN ('L1','L2','L3','L4') AND h.tier >= r.tier AND t.id <> $1 ORDER BY t.id, h.tier) c), '[]')
			FROM iam.user_roles mine JOIN iam.roles r ON r.code = mine.role_code WHERE mine.user_id = $1 AND r.tier IN ('L1','L2','L3','L4') ORDER BY r.name_th`, u.ID)
		return err
	}); err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// CreateDelegation มอบอำนาจได้เฉพาะบทบาทของตนเอง กฎสายงาน ระดับ และการห้ามมอบต่อบังคับด้วย trigger ในฐานข้อมูล
func (s *Service) CreateDelegation(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		RoleCode   string    `json:"roleCode"`
		ToUserID   uuid.UUID `json:"toUserId"`
		ValidFrom  string    `json:"validFrom"`
		ValidUntil string    `json:"validUntil"`
		Reason     string    `json:"reason"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	f := valid.Fields{}
	f.Text(&in.Reason, "reason", "โปรดระบุเหตุผล")
	f.Check(u.HasRole(in.RoleCode), "roleCode", "มอบได้เฉพาะบทบาทที่คุณถืออยู่")
	f.Check(in.ToUserID != uuid.Nil && in.ToUserID != u.ID, "toUserId", "โปรดเลือกผู้รับมอบ")
	f.Check(valid.Date(in.ValidFrom) && in.ValidFrom >= db.Today(), "validFrom", "วันเริ่มต้องไม่ก่อนวันนี้")
	f.Check(valid.Date(in.ValidUntil) && in.ValidUntil >= in.ValidFrom, "validUntil", "วันสิ้นสุดต้องไม่ก่อนวันเริ่ม")
	if err := f.Err(); err != nil {
		return err
	}
	var id uuid.UUID
	if err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) (err error) {
		id, err = idem.Create(ctx, tx, r, u.ID, in, func() (id uuid.UUID, err error) {
			var mfa, usable bool
			var name string
			if err := tx.QueryRow(ctx, `SELECT name_th, requires_mfa, EXISTS (SELECT 1 FROM iam.users WHERE id = $2 AND status = 'ACTIVE') FROM iam.roles WHERE code = $1`, in.RoleCode, in.ToUserID).Scan(&name, &mfa, &usable); err != nil {
				return id, err
			}
			if mfa && !u.MFA {
				return id, httpx.NewError(http.StatusForbidden, "MFA_REQUIRED", "การมอบอำนาจระดับ L2 ขึ้นไปต้องยืนยันตัวตนแบบ MFA")
			}
			if !usable {
				return id, httpx.Invalid(map[string]string{"toUserId": "ผู้รับมอบใช้งานระบบไม่ได้แล้ว"})
			}
			// วันสิ้นสุดนับทั้งวันตามเวลาไทย
			err = tx.QueryRow(ctx, `
				INSERT INTO iam.delegations (role_code, from_user, to_user, valid_from, valid_until, reason, created_by)
				VALUES ($1, $2, $3, greatest(now(), $4::date::timestamp AT TIME ZONE 'Asia/Bangkok'), ($5::date + 1)::timestamp AT TIME ZONE 'Asia/Bangkok' - interval '1 second', $6, $2) RETURNING id`,
				in.RoleCode, u.ID, in.ToUserID, in.ValidFrom, in.ValidUntil, in.Reason).Scan(&id)
			switch {
			case db.Violates(err, "delegation_role"):
				return id, httpx.Invalid(map[string]string{"roleCode": "มอบได้เฉพาะบทบาทที่คุณถืออยู่"})
			case db.Violates(err, "delegation_line"):
				return id, httpx.NewError(http.StatusUnprocessableEntity, "DELEGATION_LINE", "ผู้รับมอบต้องอยู่ในสายงานเดียวกัน และมีระดับเท่ากันหรือสูงกว่า")
			case db.Violates(err, "delegation_chain"):
				return id, httpx.NewError(http.StatusUnprocessableEntity, "SUB_DELEGATION", "มอบอำนาจต่อเป็นทอดไม่ได้ คุณหรือผู้รับมอบมีการมอบบทบาทนี้ในช่วงเวลาเดียวกันอยู่แล้ว")
			case err != nil:
				return id, err
			}
			if err := notify.User(ctx, tx, in.ToUserID, "DELEGATED", u.Name+" มอบอำนาจ "+name+" ให้คุณ "+in.ValidFrom+" ถึง "+in.ValidUntil, "/delegations"); err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", docDelegation, id.String(), map[string]any{"role": in.RoleCode, "to": in.ToUserID, "from_date": in.ValidFrom, "until_date": in.ValidUntil, "reason": in.Reason})
		})
		return err
	}); err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusCreated, map[string]uuid.UUID{"id": id})
}

func (s *Service) RevokeDelegation(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) error {
		var from, to uuid.UUID
		var role string
		var open bool
		err := tx.QueryRow(ctx, `
			SELECT d.from_user, d.to_user, r.name_th, d.revoked_at IS NULL AND now() <= d.valid_until FROM iam.delegations d JOIN iam.roles r ON r.code = d.role_code
			WHERE d.id = $1 AND ($3 OR $2 IN (d.from_user, d.to_user)) FOR UPDATE OF d`, id, u.ID, u.Can("settings", "READ")).Scan(&from, &to, &role, &open)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		}
		if err != nil {
			return err
		}
		if from != u.ID && !u.Can("delegation", "UPDATE") {
			return httpx.ErrForbidden
		}
		if !open {
			return httpx.ErrConflict
		}
		if _, err := tx.Exec(ctx, `UPDATE iam.delegations SET revoked_at = now() WHERE id = $1`, id); err != nil {
			return err
		}
		for _, who := range []uuid.UUID{from, to} {
			if who == u.ID {
				continue
			}
			if err := notify.User(ctx, tx, who, "DELEGATION_REVOKED", u.Name+" ยกเลิกการมอบอำนาจ "+role, "/delegations"); err != nil {
				return err
			}
		}
		return audit.Write(ctx, tx, u.ID, "REVOKE", docDelegation, id.String(), nil)
	}); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
