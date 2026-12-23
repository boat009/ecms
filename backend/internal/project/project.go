// Package project ดูแลโครงการและข้อมูลอ้างอิงที่โมดูลอื่นใช้
package project

import (
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
)

type Service struct{ db *db.DB }

func NewService(d *db.DB) *Service { return &Service{db: d} }

type Project struct {
	ID     uuid.UUID `json:"id"`
	Code   string    `json:"code"`
	Name   string    `json:"name"`
	Status string    `json:"status"`
	PM     *string   `json:"pm"`
}

type WBS struct {
	ID   uuid.UUID `json:"id"`
	Code string    `json:"code"`
	Name string    `json:"name"`
}

func list[T any](s *Service, w http.ResponseWriter, r *http.Request, sql string, args ...any) error {
	out := []T{}
	err := s.db.InTx(r.Context(), auth.Current(r.Context()).Scope, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), sql, args...)
		if err != nil {
			return err
		}
		out, err = pgx.AppendRows(out, rows, pgx.RowToStructByPos[T])
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// List คืนเฉพาะโครงการในขอบเขตของผู้ใช้ โดย Row-Level Security เป็นผู้กรอง
func (s *Service) List(w http.ResponseWriter, r *http.Request) error {
	return list[Project](s, w, r, `
		SELECT p.id, p.code, p.name, p.status, u.display_name FROM project.projects p LEFT JOIN iam.users u ON u.id = p.pm_id ORDER BY p.code`)
}

// ListWBS คืน WBS ที่มี Control Budget ในโครงการ
func (s *Service) ListWBS(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	return list[WBS](s, w, r, `
		SELECT w.id, w.code, w.name_th FROM project.wbs_codes w JOIN cost.project_budgets b ON b.wbs_id = w.id
		WHERE b.project_id = $1 AND w.is_active ORDER BY w.code`, id)
}
