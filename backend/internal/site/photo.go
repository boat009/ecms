package site

import (
	"context"
	"log/slog"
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

const maxPhotos = 30

type Photo struct {
	ID               uuid.UUID `json:"id"`
	Latitude         *float64  `json:"latitude"`
	Longitude        *float64  `json:"longitude"`
	DeviceCapturedAt time.Time `json:"deviceCapturedAt"`
	ServerSyncedAt   time.Time `json:"serverSyncedAt"`
	DelayedSync      bool      `json:"delayedSync"`
	ClockSuspect     bool      `json:"clockSuspect"`
}

// listPhotos column เป็นค่าคงที่ในโค้ดเท่านั้น พิกัดเป็นข้อมูลส่วนบุคคล แสดงเฉพาะผู้ถ่ายและผู้อนุมัติ (NFR-2.3)
func listPhotos(ctx context.Context, tx pgx.Tx, column string, owner uuid.UUID, located bool) ([]Photo, error) {
	return db.List[Photo](ctx, tx, `
		SELECT a.id, CASE WHEN $2 THEN a.latitude::float8 END, CASE WHEN $2 THEN a.longitude::float8 END, a.device_captured_at, a.server_synced_at, a.delayed_sync, a.clock_suspect
		FROM site.photos p JOIN core.attachments a ON a.id = p.attachment_id WHERE p.`+column+` = $1 ORDER BY a.device_captured_at, a.id`, owner, located)
}

// album คือเอกสารที่แนบรูปได้ draft ล็อกเอกสารที่ผู้ใช้ยังแก้ได้และคืนโครงการ
type album struct {
	docType, column string
	draft           func(context.Context, pgx.Tx, *auth.User, uuid.UUID) (project uuid.UUID, err error)
}

var (
	inspectionAlbum = album{docInspection, "inspection_id", func(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID) (uuid.UUID, error) {
		d, err := draftInspection(ctx, tx, u, id)
		return d.ProjectID, err
	}}
	safetyAlbum = album{docSafety, "safety_id", func(ctx context.Context, tx pgx.Tx, u *auth.User, id uuid.UUID) (uuid.UUID, error) {
		d, err := openSafety(ctx, tx, id)
		if err == nil && d.Creator != u.ID {
			err = httpx.ErrForbidden
		}
		return d.ProjectID, err
	}}
)

func photoIDs(r *http.Request) (owner, photo uuid.UUID, err error) {
	if owner, err = httpx.PathID(r, "id"); err == nil {
		photo, err = httpx.PathID(r, "photoId")
	}
	return owner, photo, err
}

func (s *Service) putPhoto(a album) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, photoID, err := photoIDs(r)
		if err != nil {
			return err
		}
		photo, err := attach.ReadPhoto(w, r)
		if err != nil {
			return err
		}
		ctx, u := r.Context(), auth.Current(r.Context())
		err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
			project, err := a.draft(ctx, tx, u, id)
			if err != nil {
				return err
			}
			var count int
			if err := tx.QueryRow(ctx, `SELECT count(*) FROM site.photos WHERE `+a.column+` = $1 AND attachment_id <> $2`, id, photoID).Scan(&count); err != nil {
				return err
			}
			if count >= maxPhotos {
				return httpx.NewError(http.StatusUnprocessableEntity, "TOO_MANY_PHOTOS", "เอกสารหนึ่งฉบับมีรูปได้ไม่เกิน 30 รูป")
			}
			added, err := attach.Save(ctx, tx, s.photos, photoID, attach.Owner{Type: a.docType, ID: id, ProjectID: &project}, photo, u.ID)
			if err != nil || !added {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO site.photos (attachment_id, project_id, `+a.column+`) VALUES ($1, $2, $3)`, photoID, project, id); err != nil {
				return err
			}
			return audit.Write(ctx, tx, u.ID, "ADD_PHOTO", a.docType, id.String(), map[string]any{"photo": photoID, "delayed_sync": photo.DelayedSync, "clock_suspect": photo.Suspect})
		})
		if err != nil {
			return err
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
}

func (s *Service) deletePhoto(a album) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, photoID, err := photoIDs(r)
		if err != nil {
			return err
		}
		ctx, u := r.Context(), auth.Current(r.Context())
		var key string
		err = s.db.InTx(ctx, u.Scope, func(tx pgx.Tx) error {
			if _, err := a.draft(ctx, tx, u, id); err != nil {
				return err
			}
			tag, err := tx.Exec(ctx, `DELETE FROM site.photos WHERE attachment_id = $1 AND `+a.column+` = $2`, photoID, id)
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return httpx.ErrNotFound
			}
			if err := tx.QueryRow(ctx, `DELETE FROM core.attachments WHERE id = $1 RETURNING object_key`, photoID).Scan(&key); err != nil {
				return err
			}
			return audit.Write(ctx, tx, u.ID, "REMOVE_PHOTO", a.docType, id.String(), map[string]any{"photo": photoID})
		})
		if err != nil {
			return err
		}
		if err := s.photos.Delete(ctx, key); err != nil { // แถวถูกลบแล้ว ไฟล์ที่ค้างจึงไม่มีใครเปิดได้
			slog.WarnContext(ctx, "delete photo", "key", key, "error", err)
		}
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
}

func (s *Service) getPhoto(a album) httpx.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) error {
		id, photoID, err := photoIDs(r)
		if err != nil {
			return err
		}
		ctx := r.Context()
		return s.db.InTx(ctx, auth.Current(ctx).Scope, func(tx pgx.Tx) error {
			var visible bool // RLS กรองรูปของโครงการนอกขอบเขต
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM site.photos WHERE attachment_id = $1 AND `+a.column+` = $2)`, photoID, id).Scan(&visible); err != nil {
				return err
			}
			if !visible {
				return httpx.ErrNotFound
			}
			return attach.Serve(ctx, w, tx, s.photos, photoID, a.docType, id)
		})
	}
}

func (s *Service) PutInspectionPhoto() httpx.HandlerFunc    { return s.putPhoto(inspectionAlbum) }
func (s *Service) DeleteInspectionPhoto() httpx.HandlerFunc { return s.deletePhoto(inspectionAlbum) }
func (s *Service) GetInspectionPhoto() httpx.HandlerFunc    { return s.getPhoto(inspectionAlbum) }
func (s *Service) PutSafetyPhoto() httpx.HandlerFunc        { return s.putPhoto(safetyAlbum) }
func (s *Service) DeleteSafetyPhoto() httpx.HandlerFunc     { return s.deletePhoto(safetyAlbum) }
func (s *Service) GetSafetyPhoto() httpx.HandlerFunc        { return s.getPhoto(safetyAlbum) }
