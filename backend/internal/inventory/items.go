package inventory

import (
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
)

type Service struct{ db *db.DB }

func NewService(d *db.DB) *Service { return &Service{db: d} }

type Item struct {
	ID   uuid.UUID `json:"id"`
	Code string    `json:"code"`
	Name string    `json:"name"`
	Spec string    `json:"spec"`
	Unit string    `json:"unit"`
}

// ListItems ไม่ส่งราคาอ้างอิง เพราะผู้ใช้หน้างานเรียกใช้ด้วย (SRS 2.2)
func (s *Service) ListItems(w http.ResponseWriter, r *http.Request) error {
	items := []Item{}
	err := s.db.InTx(r.Context(), db.Scope{}, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT id, code, name, spec, unit FROM inventory.items WHERE status = 'ACTIVE' ORDER BY code`)
		if err != nil {
			return err
		}
		items, err = pgx.AppendRows(items, rows, pgx.RowToStructByPos[Item])
		return err
	})
	if err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, items)
}
