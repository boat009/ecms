// Package oversight ดูแลหน้าตรวจสอบย้อนหลัง: รายการผิดปกติของการควบคุม (SOD-02) และการทบทวนสิทธิ์รายไตรมาส (NFR-3.2)
package oversight

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/notify"
	"ecms/backend/internal/platform/valid"
)

// JobQuarter เปิดรอบทบทวนสิทธิ์ของไตรมาสและเตือนผู้ตรวจสอบภายใน
const JobQuarter = "audit.quarter"

type Service struct{ db *db.DB }

func NewService(d *db.DB) *Service { return &Service{db: d} }

// ---- รายการผิดปกติ

type Exception struct {
	ID           uuid.UUID      `json:"id"`
	Type         string         `json:"type"`
	DocType      string         `json:"docType"`
	DocID        uuid.UUID      `json:"docId"`
	DocNo        string         `json:"docNo"`
	Detail       map[string]any `json:"detail"`
	ProjectCode  *string        `json:"projectCode"`
	RaisedBy     string         `json:"raisedBy"`
	RaisedAt     time.Time      `json:"raisedAt"`
	ReviewerRole string         `json:"reviewerRole"`
	ReviewedBy   *string        `json:"reviewedBy"`
	ReviewedAt   *time.Time     `json:"reviewedAt"`
	ReviewNote   *string        `json:"reviewNote"`
	CanReview    bool           `json:"canReview"`
}

func roles(u *auth.User) []string {
	out := make([]string, len(u.Roles))
	for i, r := range u.Roles {
		out[i] = r.Code
	}
	return out
}

// ผู้ตรวจสอบภายในเห็นทุกรายการ คนอื่นเห็นเฉพาะรายการที่บทบาทของตนต้องตรวจ และไม่มีใครตรวจรายการที่ตนเองทำ
const exceptionSQL = `
	SELECT e.id, e.exception_type, e.doc_type, e.doc_id, coalesce(e.detail ->> 'doc_no', ''), e.detail - 'doc_no', p.code, u.display_name, e.raised_at, e.reviewer_role, v.display_name, e.reviewed_at, e.review_note,
	  e.reviewed_at IS NULL AND e.reviewer_role = ANY ($2) AND e.raised_by <> $1
	FROM core.control_exceptions e JOIN iam.users u ON u.id = e.raised_by LEFT JOIN iam.users v ON v.id = e.reviewed_by LEFT JOIN project.projects p ON p.id = e.project_id
	WHERE (e.reviewer_role = ANY ($2) OR 'INTERNAL_AUDIT' = ANY ($2))`

func (s *Service) ListExceptions(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var out []Exception
	if err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[Exception](ctx, tx, exceptionSQL+` ORDER BY e.reviewed_at IS NOT NULL, e.raised_at DESC LIMIT 1000`, u.ID, roles(u))
		return err
	}); err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

func (s *Service) ReviewException(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Note string `json:"note"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	f := valid.Fields{}
	f.Text(&in.Note, "note", "โปรดระบุผลการตรวจ")
	if err := f.Err(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		found, err := db.List[Exception](ctx, tx, exceptionSQL+` AND e.id = $3 FOR UPDATE OF e`, u.ID, roles(u), id)
		if err != nil {
			return err
		}
		if len(found) == 0 {
			return httpx.ErrNotFound
		}
		if found[0].ReviewedAt != nil {
			return httpx.ErrConflict
		}
		if !found[0].CanReview {
			return httpx.ErrForbidden
		}
		if _, err := tx.Exec(ctx, `UPDATE core.control_exceptions SET reviewed_by = $2, reviewed_at = now(), review_note = $3 WHERE id = $1`, id, u.ID, in.Note); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "REVIEW", "CONTROL_EXCEPTION", id.String(), map[string]any{"type": found[0].Type, "doc_no": found[0].DocNo, "note": in.Note})
	}); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// ---- ทบทวนสิทธิ์รายไตรมาส

func quarter(now time.Time) string {
	now = now.In(db.Bangkok)
	return fmt.Sprintf("%d-Q%d", now.Year(), (int(now.Month())+2)/3)
}

// QuarterKey คืน dedupe key ของไตรมาสปัจจุบัน
func QuarterKey(now time.Time) string { return JobQuarter + ":" + quarter(now) }

// OpenQuarter ถ่ายสำเนาบทบาทของผู้ใช้ทุกคนที่ยังใช้งานได้ ทำซ้ำได้โดยไม่ทับผลที่ทบทวนแล้ว
func (s *Service) OpenQuarter(ctx context.Context) error {
	return s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error {
		name := quarter(time.Now())
		tag, err := tx.Exec(ctx, `
			INSERT INTO iam.access_reviews (quarter, user_id, role_code) SELECT $1, ur.user_id, ur.role_code FROM iam.user_roles ur JOIN iam.users u ON u.id = ur.user_id AND u.status = 'ACTIVE' AND NOT u.is_system
			ON CONFLICT DO NOTHING`, name)
		if err != nil || tag.RowsAffected() == 0 {
			return err
		}
		if err := notify.Role(ctx, tx, "INTERNAL_AUDIT", "ACCESS_REVIEW", "ถึงรอบทบทวนสิทธิ์ผู้ใช้ "+name, "/access-reviews"); err != nil {
			return err
		}
		return notify.Role(ctx, tx, "INTERNAL_AUDIT", "MD_DOCUMENTS", "รายงานเอกสารที่ MD จัดทำเองของไตรมาสก่อนพร้อมแล้ว", "/reports/md-documents")
	})
}

type AccessReview struct {
	ID          uuid.UUID  `json:"id"`
	Quarter     string     `json:"quarter"`
	UserID      uuid.UUID  `json:"userId"`
	EmployeeID  *string    `json:"employeeId"`
	UserName    string     `json:"userName"`
	RoleCode    string     `json:"roleCode"`
	RoleName    string     `json:"roleName"`
	GrantedAt   *time.Time `json:"grantedAt"`
	StillActive bool       `json:"stillActive"`
	LastSeenAt  *time.Time `json:"lastSeenAt"`
	Decision    *string    `json:"decision"`
	ReviewedBy  *string    `json:"reviewedBy"`
	ReviewedAt  *time.Time `json:"reviewedAt"`
	IsSelf      bool       `json:"isSelf"`
}

func (s *Service) ListReviews(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	var out []AccessReview
	if err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		out, err = db.List[AccessReview](ctx, tx, `
			SELECT a.id, a.quarter, u.id, u.employee_id, u.display_name, a.role_code, r.name_th, ur.granted_at, ur.user_id IS NOT NULL AND u.status = 'ACTIVE',
			  (SELECT max(last_seen_at) FROM iam.sessions s WHERE s.user_id = u.id), a.decision, v.display_name, a.reviewed_at, a.user_id = $1
			FROM iam.access_reviews a JOIN iam.users u ON u.id = a.user_id JOIN iam.roles r ON r.code = a.role_code LEFT JOIN iam.user_roles ur ON ur.user_id = a.user_id AND ur.role_code = a.role_code
			LEFT JOIN iam.users v ON v.id = a.reviewed_by
			WHERE a.quarter IN (SELECT DISTINCT quarter FROM iam.access_reviews ORDER BY quarter DESC LIMIT 8) ORDER BY a.quarter DESC, r.name_th, u.display_name`, u.ID)
		return err
	}); err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// Decide บันทึกผลทบทวน ผลให้ถอนสิทธิ์จะแจ้งผู้ดูแลระบบ เพราะผู้ตรวจสอบไม่มีหน้าที่แก้สิทธิ์เอง (SOD-10)
func (s *Service) Decide(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in struct {
		Decision string `json:"decision"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if in.Decision != "KEEP" && in.Decision != "REVOKE" {
		return httpx.Invalid(map[string]string{"decision": "เลือกคงสิทธิ์หรือถอนสิทธิ์"})
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		var user uuid.UUID
		var name, role string
		var decided bool
		err := tx.QueryRow(ctx, `
			SELECT a.user_id, u.display_name, r.name_th, a.decision IS NOT NULL FROM iam.access_reviews a JOIN iam.users u ON u.id = a.user_id JOIN iam.roles r ON r.code = a.role_code WHERE a.id = $1 FOR UPDATE OF a`, id).
			Scan(&user, &name, &role, &decided)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		}
		if err != nil {
			return err
		}
		if decided {
			return httpx.ErrConflict
		}
		if user == u.ID {
			return httpx.NewError(http.StatusForbidden, "OWN_ACCESS", "ทบทวนสิทธิ์ของตนเองไม่ได้")
		}
		if _, err := tx.Exec(ctx, `UPDATE iam.access_reviews SET decision = $2, reviewed_by = $3, reviewed_at = now() WHERE id = $1`, id, in.Decision, u.ID); err != nil {
			return err
		}
		if in.Decision == "REVOKE" {
			if err := notify.Role(ctx, tx, "SYSTEM_ADMIN", "ACCESS_REVOKE", "โปรดถอนบทบาท "+role+" ของ "+name+" ตามผลทบทวนสิทธิ์", "/access-reviews"); err != nil {
				return err
			}
		}
		return audit.Write(ctx, tx, u.ID, "REVIEW", "ACCESS_REVIEW", id.String(), map[string]any{"user": user, "role": role, "decision": in.Decision})
	}); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
