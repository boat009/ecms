// Package site ดูแลงานคุณภาพและความปลอดภัยหน้างาน
package site

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/platform/db"
)

// InspectReturn บันทึกผลประเมินสภาพวัสดุสิ้นเปลืองก่อนส่งคืนคลัง HQ (FR-3.7 และ FR-6.1) ไม่ผ่านแปลว่าคืนไม่ได้ จึงไม่เปิด NCR
func InspectReturn(ctx context.Context, tx pgx.Tx, project uuid.UUID, wbs *uuid.UUID, passed bool, inspector, requester uuid.UUID) (id uuid.UUID, err error) {
	docNo, err := db.NextDocNo(ctx, tx, "IR")
	if err != nil {
		return id, err
	}
	result, status := "FAILED", "RETURNED"
	if passed {
		result, status = "PASSED", "QC_PASSED"
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO site.inspection_requests (doc_no, project_id, purpose, wbs_id, result, status, inspected_by, inspected_at, created_by)
		VALUES ($1, $2, 'CONSUMABLE_RETURN', $3, $4, $5, $6, now(), $7) RETURNING id`, docNo, project, wbs, result, status, inspector, requester).Scan(&id)
	return id, err
}
