package oversight

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/platform/audit"
	"ecms/backend/internal/platform/blob"
	"ecms/backend/internal/platform/db"
)

// JobPhotos ลบรูปที่พ้นระยะเก็บรักษา (NFR-2.3)
const JobPhotos = "photo.purge"

// duePhotos คือรูปที่ลบได้แล้ว
//   - รูปความคืบหน้า คุณภาพ และความปลอดภัย: 5 ปีหลังปิดโครงการ
//   - หลักฐานการเงินและการตรวจรับ รวมรูปตรวจคุณภาพที่ใช้เบิกงวดผู้รับเหมา: 10 ปีนับจากสิ้นปีที่ส่งรูป และโครงการต้องปิดแล้ว
//
// ไฟล์ e-Tax ไม่ใช่รูปและมีกฎหมายกำกับแยก งานนี้จึงไม่แตะ
const duePhotos = `
	FROM core.attachments a LEFT JOIN project.projects p ON p.id = a.project_id
	WHERE a.source <> 'EXTERNAL_SYSTEM' AND coalesce(a.retain_until, '-infinity') < current_date AND (a.project_id IS NULL OR p.status = 'CLOSED')
	  AND CASE WHEN a.is_financial_evidence OR a.entity_type = 'INSPECTION' AND EXISTS (SELECT 1 FROM subcon.ipcs i WHERE i.inspection_id = a.entity_id)
	    THEN date_trunc('year', a.server_synced_at AT TIME ZONE 'Asia/Bangkok') + interval '11 years' <= now() AT TIME ZONE 'Asia/Bangkok'
	    ELSE p.closed_at + interval '5 years' < now() END`

// PurgePhotos ลบทีละเอกสาร คืนจำนวนรูปที่ลบ เอกสารที่ลบไม่สำเร็จไม่ขวางเอกสารอื่น
func (s *Service) PurgePhotos(ctx context.Context, files blob.Store) (int, error) {
	type owner struct {
		Type string
		ID   uuid.UUID
	}
	var owners []owner
	if err := s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) (err error) {
		owners, err = db.List[owner](ctx, tx, `SELECT DISTINCT a.entity_type, a.entity_id`+duePhotos)
		return err
	}); err != nil {
		return 0, err
	}
	total := 0
	var failed []error
	for _, o := range owners {
		n := 0
		if err := s.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) (err error) {
			n, err = purge(ctx, tx, files, o.Type, o.ID)
			return err
		}); err != nil {
			failed = append(failed, fmt.Errorf("%s %s: %w", o.Type, o.ID, err))
			continue
		}
		total += n
	}
	return total, errors.Join(failed...)
}

func purge(ctx context.Context, tx pgx.Tx, files blob.Store, ownerType string, owner uuid.UUID) (int, error) {
	photos, err := db.List[struct {
		ID        uuid.UUID
		Key, Hash string
	}](ctx, tx, `SELECT a.id, a.object_key, encode(a.sha256, 'hex')`+duePhotos+` AND a.entity_type = $1 AND a.entity_id = $2 ORDER BY a.id FOR UPDATE OF a`, ownerType, owner)
	if err != nil || len(photos) == 0 {
		return 0, err
	}
	ids, hashes := make([]uuid.UUID, len(photos)), make([]string, len(photos))
	for i, p := range photos {
		// ลบไฟล์ก่อน ถ้าล้มเหลวกลางทาง แถวในฐานข้อมูลยังอยู่และรอบถัดไปทำต่อได้
		if err := files.Delete(ctx, p.Key); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return 0, err
		}
		ids[i], hashes[i] = p.ID, p.Hash
	}
	for _, q := range []string{
		`DELETE FROM site.photos WHERE attachment_id = ANY ($1)`,
		`DELETE FROM project.daily_report_photos WHERE attachment_id = ANY ($1)`,
		`DELETE FROM core.attachments WHERE id = ANY ($1)`,
	} {
		if _, err := tx.Exec(ctx, q, ids); err != nil {
			return 0, err
		}
	}
	return len(photos), audit.Write(ctx, tx, audit.SystemUser, "PURGE_PHOTOS", ownerType, owner.String(), map[string]any{"photos": len(photos), "sha256": hashes})
}
