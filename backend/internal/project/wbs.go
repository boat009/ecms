package project

import (
	"errors"
	"net/http"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
	"ecms/backend/internal/platform/idem"
	"ecms/backend/internal/platform/valid"
)

type WBS struct {
	ID   uuid.UUID `json:"id"`
	Code string    `json:"code"`
	Name string    `json:"name"`
}

// ListWBS คืน WBS ที่มี Control Budget ในโครงการ
func (s *Service) ListWBS(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return list[WBS](s, w, r, `
		SELECT w.id, w.code, w.name_th FROM project.wbs_codes w JOIN cost.project_budgets b ON b.wbs_id = w.id
		WHERE b.project_id = $1 ORDER BY w.code`, id)
}

type WBSCode struct {
	WBS
	IsActive bool `json:"isActive"`
}

const wbsSQL = `SELECT id, code, name_th, is_active FROM project.wbs_codes`

// ListWBSCodes คืนรหัสต้นทุนมาตรฐานทั้งบริษัท (A-1)
func (s *Service) ListWBSCodes(w http.ResponseWriter, r *http.Request) error {
	return list[WBSCode](s, w, r, wbsSQL+` ORDER BY code`)
}

type WBSInput struct {
	Code     string `json:"code"`
	Name     string `json:"name"`
	IsActive bool   `json:"isActive"`
}

var wbsCode = regexp.MustCompile(`^[A-Z0-9][A-Z0-9.-]{0,19}$`)

func (in *WBSInput) validate() error {
	f := valid.Fields{}
	in.Code = strings.ToUpper(strings.TrimSpace(in.Code))
	f.Check(wbsCode.MatchString(in.Code), "code", "ใช้ A-Z, 0-9, จุด และ - ไม่เกิน 20 ตัวอักษร")
	f.Text(&in.Name, "name", "โปรดระบุชื่อหมวดงาน")
	return f.Err()
}

func (s *Service) CreateWBSCode(w http.ResponseWriter, r *http.Request) error {
	var in WBSInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	out := WBSCode{WBS: WBS{Code: in.Code, Name: in.Name}, IsActive: in.IsActive}
	err := s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) (err error) {
		out.ID, err = idem.Create(ctx, tx, r, u.ID, in, func() (id uuid.UUID, err error) {
			err = tx.QueryRow(ctx, `INSERT INTO project.wbs_codes (code, name_th, is_active) VALUES ($1, $2, $3) RETURNING id`, in.Code, in.Name, in.IsActive).Scan(&id)
			if db.Violates(err, "wbs_codes_code_key") {
				return id, httpx.Invalid(map[string]string{"code": "รหัสนี้มีอยู่แล้ว"})
			}
			if err != nil {
				return id, err
			}
			return id, audit.Write(ctx, tx, u.ID, "CREATE", "WBS", id.String(), map[string]any{"code": in.Code, "name": in.Name})
		})
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusCreated, out)
}

// UpdateWBSCode แก้ชื่อหรือปิดใช้ รหัสเปลี่ยนไม่ได้เพราะเอกสารเดิมอ้างอิงอยู่ การปิดใช้มีผลกับ BOQ ใหม่เท่านั้น
func (s *Service) UpdateWBSCode(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	var in WBSInput
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	out := WBSCode{WBS: WBS{ID: id, Name: in.Name}, IsActive: in.IsActive}
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		var oldName string
		var oldActive bool
		err := tx.QueryRow(ctx, `SELECT code, name_th, is_active FROM project.wbs_codes WHERE id = $1 FOR UPDATE`, id).Scan(&out.Code, &oldName, &oldActive)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.ErrNotFound
		}
		if err != nil {
			return err
		}
		if in.Code != out.Code {
			return httpx.Invalid(map[string]string{"code": "เปลี่ยนรหัสไม่ได้"})
		}
		if _, err := tx.Exec(ctx, `UPDATE project.wbs_codes SET name_th = $2, is_active = $3 WHERE id = $1`, id, in.Name, in.IsActive); err != nil {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "UPDATE", "WBS", id.String(),
			map[string]any{"old_name": oldName, "name": in.Name, "old_active": oldActive, "is_active": in.IsActive})
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}
