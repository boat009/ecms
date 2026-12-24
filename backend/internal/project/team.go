package project

import (
	"context"
	"errors"
	"net/http"
	"slices"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
)

// บทบาทที่ PM เพิ่มเข้าทีมหน้างานได้ (FR-1.2)
var siteRoles = []string{"SITE_ENGINEER", "FOREMAN", "SITE_STORE", "SITE_ADMIN", "QC_ENGINEER", "SAFETY_OFFICER"}

type Member struct {
	UserID   uuid.UUID `json:"userId"`
	Name     string    `json:"name"`
	RoleCode string    `json:"roleCode"`
	Role     string    `json:"role"`
}

type Team struct {
	CanManage  bool     `json:"canManage"`
	Members    []Member `json:"members"`
	Candidates []Member `json:"candidates"`
}

func (s *Service) GetTeam(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return s.respondTeam(w, r, id)
}

func (s *Service) respondTeam(w http.ResponseWriter, r *http.Request, id uuid.UUID) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	out := Team{Candidates: []Member{}}
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		err := tx.QueryRow(ctx, `SELECT pm_id IS NOT DISTINCT FROM $2 AND status <> 'CLOSED' FROM project.projects WHERE id = $1`, id, u.ID).Scan(&out.CanManage)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		}
		if err != nil {
			return err
		}
		if out.Members, err = db.List[Member](ctx, tx, `
			SELECT u.id, u.display_name, r.code, r.name_th FROM project.project_members m JOIN iam.users u ON u.id = m.user_id JOIN iam.roles r ON r.code = m.role_code
			WHERE m.project_id = $1 AND m.removed_at IS NULL ORDER BY r.code, u.display_name`, id); err != nil || !out.CanManage {
			return err
		}
		out.Candidates, err = db.List[Member](ctx, tx, `
			SELECT u.id, u.display_name, r.code, r.name_th FROM iam.users u JOIN iam.user_roles ur ON ur.user_id = u.id JOIN iam.roles r ON r.code = ur.role_code
			WHERE u.status = 'ACTIVE' AND r.code = ANY ($2) AND NOT EXISTS (
			  SELECT 1 FROM project.project_members m WHERE m.project_id = $1 AND m.user_id = u.id AND m.role_code = r.code AND m.removed_at IS NULL)
			ORDER BY r.code, u.display_name`, id, siteRoles)
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// requirePM: เฉพาะ PM ที่ได้รับมอบหมายจัดทีมได้ โครงการนอกขอบเขตตอบ 403 ตาม FR-1.2
func requirePM(ctx context.Context, tx pgx.Tx, project, user uuid.UUID) error {
	var ok bool
	err := tx.QueryRow(ctx, `SELECT pm_id IS NOT DISTINCT FROM $2 AND status <> 'CLOSED' FROM project.projects WHERE id = $1 FOR SHARE`, project, user).Scan(&ok)
	if errors.Is(err, pgx.ErrNoRows) || err == nil && !ok {
		return httpx.ErrForbidden
	}
	return err
}

func (s *Service) AddMember(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		UserID   uuid.UUID `json:"userId"`
		RoleCode string    `json:"roleCode"`
	}
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		if err := requirePM(ctx, tx, id, u.ID); err != nil {
			return err
		}
		if !slices.Contains(siteRoles, in.RoleCode) {
			return httpx.Invalid(map[string]string{"roleCode": "บทบาทนี้ไม่ใช่ทีมหน้างาน"})
		}
		if err := requireRole(ctx, tx, in.UserID, in.RoleCode, "userId"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO project.project_members (project_id, user_id, role_code, added_by) VALUES ($1, $2, $3, $4)
			ON CONFLICT (project_id, user_id, role_code) DO UPDATE SET removed_at = NULL, added_by = excluded.added_by, added_at = now()`,
			id, in.UserID, in.RoleCode, u.ID); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "ADD_MEMBER", "PROJECT", id.String(), map[string]any{"user": in.UserID, "role": in.RoleCode})
	})
	if err != nil {
		return err
	}
	return s.respondTeam(w, r, id)
}

func (s *Service) RemoveMember(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	user, err := httpx.PathID(r, "userId")
	if err != nil {
		return err
	}
	role := r.PathValue("role")
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		if err := requirePM(ctx, tx, id, u.ID); err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			UPDATE project.project_members SET removed_at = now() WHERE project_id = $1 AND user_id = $2 AND role_code = $3 AND removed_at IS NULL`, id, user, role)
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.ErrNotFound
		}
		return audit.Write(ctx, tx, u.ID, "REMOVE_MEMBER", "PROJECT", id.String(), map[string]any{"user": user, "role": role})
	})
	if err != nil {
		return err
	}
	return s.respondTeam(w, r, id)
}
