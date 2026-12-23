package auth

import (
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
)

type DevUser struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Role string    `json:"role"`
}

// DevUsers และ DevLogin ใช้แทน SSO บนเครื่องพัฒนา config ห้ามเปิดนอก APP_ENV=development
func (s *Service) DevUsers(w http.ResponseWriter, r *http.Request) error {
	var users []DevUser
	err := s.db.InTx(r.Context(), db.Scope{}, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `
			SELECT u.id, u.display_name, string_agg(ro.name_th, ', ' ORDER BY ro.code)
			FROM iam.users u JOIN iam.user_roles ur ON ur.user_id = u.id JOIN iam.roles ro ON ro.code = ur.role_code
			WHERE u.status = 'ACTIVE' GROUP BY u.id ORDER BY u.employee_id`)
		if err != nil {
			return err
		}
		users, err = pgx.CollectRows(rows, pgx.RowToStructByPos[DevUser])
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, users)
}

func (s *Service) DevLogin(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		UserID uuid.UUID `json:"userId"`
		MFA    bool      `json:"mfa"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	if err := s.StartSession(w, r, in.UserID, in.MFA); err != nil {
		if db.Violates(err, "sessions_user_id_fkey") {
			return httpx.ErrNotFound
		}
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
