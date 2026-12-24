package procurement

import (
	"context"
	"net/http"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/attach"
	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/httpx"
)

const maxReceiptPhotos = 30

type ReceiptPhoto struct {
	ID               uuid.UUID `json:"id"`
	Latitude         *float64  `json:"latitude"`
	Longitude        *float64  `json:"longitude"`
	DeviceCapturedAt time.Time `json:"deviceCapturedAt"`
	ServerSyncedAt   time.Time `json:"serverSyncedAt"`
	DelayedSync      bool      `json:"delayedSync"`
	ClockSuspect     bool      `json:"clockSuspect"`
}

// receiptPhotos พิกัดเห็นเฉพาะผู้ถ่ายและผู้ตรวจส่วนที่รับเกิน (NFR-2.3)
func receiptPhotos(ctx context.Context, tx pgx.Tx, receipt, viewer uuid.UUID, reviewer bool) ([]ReceiptPhoto, error) {
	return db.List[ReceiptPhoto](ctx, tx, `
		SELECT id, CASE WHEN $4 OR uploaded_by = $3 THEN latitude::float8 END, CASE WHEN $4 OR uploaded_by = $3 THEN longitude::float8 END,
		  device_captured_at, server_synced_at, delayed_sync, clock_suspect
		FROM core.attachments WHERE entity_type = $1 AND entity_id = $2 ORDER BY device_captured_at, id`, docGR, receipt, viewer, reviewer)
}

// PutReceiptPhoto รับรูปหลักฐานจากผู้รับของตาม id ที่แอปสร้าง ส่งรูปเดิมซ้ำได้
// ใบรับของลงบัญชีไปแล้วตอนรูปมาถึง จึงเพิ่มรูปได้แต่ลบหรือแทนที่ไม่ได้
func (s *Service) PutReceiptPhoto(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	photoID, err := httpx.PathID(r, "photoId")
	if err != nil {
		return err
	}
	photo, err := attach.ReadPhoto(w, r)
	if err != nil {
		return err
	}
	if photo.TaskID != nil {
		return httpx.Invalid(map[string]string{"taskId": "รูปรับของไม่ผูกกับงานในแผน"})
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		type owner struct {
			Project    *uuid.UUID
			ReceivedBy uuid.UUID
		}
		list, err := db.List[owner](ctx, tx, `SELECT project_id, received_by FROM procurement.goods_receipts WHERE id = $1 FOR UPDATE`, id)
		if err != nil {
			return err
		}
		if len(list) == 0 {
			return httpx.ErrNotFound
		}
		if list[0].ReceivedBy != u.ID {
			return httpx.ErrForbidden
		}
		var others int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM core.attachments WHERE entity_type = $1 AND entity_id = $2 AND id <> $3`, docGR, id, photoID).Scan(&others); err != nil {
			return err
		}
		if others >= maxReceiptPhotos {
			return httpx.NewError(http.StatusUnprocessableEntity, "TOO_MANY_PHOTOS", "ใบรับของหนึ่งใบมีรูปได้ไม่เกิน 30 รูป")
		}
		added, err := attach.Save(ctx, tx, s.photos, photoID, attach.Owner{Type: docGR, ID: id, ProjectID: list[0].Project, Financial: true}, photo, u.ID)
		if err != nil || !added {
			return err
		}
		return audit.Write(ctx, tx, u.ID, "ADD_PHOTO", docGR, id.String(), map[string]any{"photo": photoID, "delayed_sync": photo.DelayedSync, "clock_suspect": photo.Suspect})
	})
	if err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

func (s *Service) GetReceiptPhoto(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.PathID(r, "id")
	if err != nil {
		return err
	}
	photoID, err := httpx.PathID(r, "photoId")
	if err != nil {
		return err
	}
	ctx, u := r.Context(), auth.Current(r.Context())
	return s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
		var visible bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM procurement.goods_receipts WHERE id = $1)`, id).Scan(&visible); err != nil {
			return err
		}
		if !visible {
			return httpx.ErrNotFound
		}
		return attach.Serve(ctx, w, tx, s.photos, photoID, docGR, id)
	})
}
