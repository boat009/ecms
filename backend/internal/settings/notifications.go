package settings

import (
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
)

// Notification ของการอนุมัติมี DocType และ DocID เพื่อให้เปิดเอกสารได้โดยตรง เรื่องอื่นใช้ Link
type Notification struct {
	ID        uuid.UUID  `json:"id"`
	Kind      string     `json:"kind"`
	Title     string     `json:"title"`
	Link      *string    `json:"link"`
	DocType   *string    `json:"docType"`
	DocID     *uuid.UUID `json:"docId"`
	CreatedAt time.Time  `json:"createdAt"`
	Read      bool       `json:"read"`
}

func (s *Service) ListNotifications(w http.ResponseWriter, r *http.Request) error {
	ctx, u := r.Context(), auth.Current(r.Context())
	out := struct {
		Unread int            `json:"unread"`
		Items  []Notification `json:"items"`
	}{}
	if err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) (err error) {
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM core.notifications WHERE user_id = $1 AND read_at IS NULL`, u.ID).Scan(&out.Unread); err != nil {
			return err
		}
		out.Items, err = db.List[Notification](ctx, tx, `
			SELECT n.id, n.kind, n.title, n.link, q.doc_type, q.doc_id, n.created_at, n.read_at IS NOT NULL
			FROM core.notifications n LEFT JOIN core.approval_requests q ON n.link = '/approvals/' || q.id
			WHERE n.user_id = $1 ORDER BY n.created_at DESC, n.id LIMIT 200`, u.ID)
		return err
	}); err != nil {
		return err
	}
	return httpx.JSON(w, http.StatusOK, out)
}

// ReadNotifications ทำเครื่องหมายว่าอ่านแล้วตามรายการ รายการว่างคือทั้งหมด
func (s *Service) ReadNotifications(w http.ResponseWriter, r *http.Request) error {
	var in struct {
		IDs []uuid.UUID `json:"ids"`
	}
	if err := httpx.Decode(w, r, &in); err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	if err := s.db.InTx(ctx, db.Scope{}, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE core.notifications SET read_at = now() WHERE user_id = $1 AND read_at IS NULL AND (coalesce(cardinality($2::uuid[]), 0) = 0 OR id = ANY ($2))`, u.ID, in.IDs)
		return err
	}); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
