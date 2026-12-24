package settings

import (
	"errors"
	"fmt"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/valid"
)

// Holder คือผู้ถือบทบาท Alternates เรียงตามลำดับที่ระบบจะเลือกเมื่อเจ้าตัวอนุมัติไม่ได้ (SRS 6.2 ข้อ 1)
type Holder struct {
	UserID     uuid.UUID   `json:"userId"`
	Name       string      `json:"name"`
	Active     bool        `json:"active"`
	Primary    bool        `json:"primary"`
	Alternates []uuid.UUID `json:"alternates"`
}

type ApproverRole struct {
	RoleCode     string   `json:"roleCode"`
	RoleName     string   `json:"roleName"`
	Tier         string   `json:"tier"`
	UsesPrimary  bool     `json:"usesPrimary"`
	FallbackRole *string  `json:"fallbackRole"`
	Holders      []Holder `json:"holders"`
	Stuck        []string `json:"stuck"`
}

const approverSQL = `
	SELECT r.code, r.name_th, r.tier, r.code <> 'PM', f.name_th,
	  coalesce((SELECT jsonb_agg(jsonb_build_object('userId', u.id, 'name', u.display_name, 'active', u.status = 'ACTIVE', 'primary', ur.is_primary,
	      'alternates', coalesce((SELECT jsonb_agg(a.alternate_id ORDER BY a.priority, a.id) FROM iam.approver_alternates a WHERE a.role_code = r.code AND a.user_id = u.id), '[]')) ORDER BY ur.is_primary DESC, u.display_name)
	    FROM iam.user_roles ur JOIN iam.users u ON u.id = ur.user_id WHERE ur.role_code = r.code AND (u.status = 'ACTIVE' OR ur.is_primary)), '[]'),
	  ARRAY(SELECT q.doc_no FROM core.approval_slots s JOIN core.approval_requests q ON q.id = s.request_id AND q.status = 'PENDING' JOIN iam.users u ON u.id = s.assigned_to AND u.status <> 'ACTIVE'
	    WHERE s.role_code = r.code AND s.status = 'WAITING' ORDER BY q.doc_no)
	FROM iam.roles r LEFT JOIN iam.roles f ON f.code = r.fallback_role WHERE r.tier IN ('L1','L2','L3','L4')`

func (s *Service) ListApprovers(w http.ResponseWriter, r *http.Request) error {
	var out []ApproverRole
	if err := s.db.InTx(r.Context(), db.Scope{}, func(tx pgx.Tx) (err error) {
		out, err = db.List[ApproverRole](r.Context(), tx, approverSQL+` ORDER BY r.tier DESC, r.name_th`)
		return err
	}); err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// SetApprovers ตั้งผู้อนุมัติหลักและผู้อนุมัติทดแทนของบทบาทหนึ่งทั้งชุด แล้วย้ายเอกสารที่ค้างอยู่กับผู้ที่พ้นหน้าที่
func (s *Service) SetApprovers(w http.ResponseWriter, r *http.Request) error {
	role := r.PathValue("role")
	var in struct {
		PrimaryID  *uuid.UUID `json:"primaryId"`
		Alternates []struct {
			UserID       uuid.UUID   `json:"userId"`
			AlternateIDs []uuid.UUID `json:"alternateIds"`
		} `json:"alternates"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	var out ApproverRole
	if err := s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		var usesPrimary bool
		err := tx.QueryRow(ctx, `SELECT code <> 'PM' FROM iam.roles WHERE code = $1 AND tier IN ('L1','L2','L3','L4') FOR UPDATE`, role).Scan(&usesPrimary)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		}
		if err != nil {
			return err
		}
		rows, err := tx.Query(ctx, `SELECT ur.user_id FROM iam.user_roles ur JOIN iam.users u ON u.id = ur.user_id AND u.status = 'ACTIVE' WHERE ur.role_code = $1 FOR UPDATE OF ur`, role)
		if err != nil {
			return err
		}
		holders, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
		if err != nil {
			return err
		}
		holds := map[uuid.UUID]bool{}
		for _, id := range holders {
			holds[id] = true
		}
		f := valid.Fields{}
		if usesPrimary {
			f.Check(in.PrimaryID != nil && holds[*in.PrimaryID], "primaryId", "เลือกผู้อนุมัติหลักจากผู้ถือบทบาทที่ยังใช้งานอยู่")
		} else {
			f.Check(in.PrimaryID == nil, "primaryId", "PM มาจากผู้ดูแลโครงการ จึงไม่มีผู้อนุมัติหลัก")
		}
		seen := map[[2]uuid.UUID]bool{}
		for i, a := range in.Alternates {
			field := fmt.Sprintf("alternates.%d", i)
			f.Check(holds[a.UserID], field, "ไม่ใช่ผู้ถือบทบาทที่ยังใช้งานอยู่")
			for _, alt := range a.AlternateIDs {
				pair := [2]uuid.UUID{a.UserID, alt}
				f.Check(alt != a.UserID && holds[alt] && !seen[pair], field, "ผู้อนุมัติทดแทนต้องเป็นคนอื่นที่ถือบทบาทเดียวกัน และไม่ซ้ำกัน")
				seen[pair] = true
			}
		}
		if err := f.Err(); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM iam.approver_alternates WHERE role_code = $1`, role); err != nil {
			return err
		}
		for _, a := range in.Alternates {
			for n, alt := range a.AlternateIDs {
				if _, err := tx.Exec(ctx, `INSERT INTO iam.approver_alternates (role_code, user_id, alternate_id, priority) VALUES ($1, $2, $3, $4)`, role, a.UserID, alt, n+1); err != nil {
					return err
				}
			}
		}
		if usesPrimary {
			if _, err := tx.Exec(ctx, `UPDATE iam.user_roles SET is_primary = false WHERE role_code = $1 AND is_primary AND user_id <> $2`, role, in.PrimaryID); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE iam.user_roles SET is_primary = true WHERE role_code = $1 AND user_id = $2`, role, in.PrimaryID); err != nil {
				return err
			}
		}
		if _, err := approval.Rescue(ctx, tx, role, u.ID); err != nil {
			return err
		}
		if err := audit.Write(ctx, tx, u.ID, "SET_APPROVERS", "ROLE", role, map[string]any{"primary": in.PrimaryID, "alternates": in.Alternates}); err != nil {
			return err
		}
		list, err := db.List[ApproverRole](ctx, tx, approverSQL+` AND r.code = $1`, role)
		if err == nil {
			out = list[0]
		}
		return err
	}); err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}
