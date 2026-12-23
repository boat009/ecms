// Package audit เขียน audit log ใน transaction เดียวกับการเปลี่ยนแปลง ลำดับและ hash ออกโดย trigger ในฐานข้อมูล
package audit

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// SystemUser คือผู้ใช้ SYSTEM ที่ migration สร้างไว้
var SystemUser = uuid.MustParse("00000000-0000-0000-0000-000000000001")

type requestIDKey struct{}

func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey{}, id)
}

func Write(ctx context.Context, tx pgx.Tx, actor uuid.UUID, action, entityType, entityID string, detail map[string]any) error {
	if detail == nil {
		detail = map[string]any{}
	}
	requestID, _ := ctx.Value(requestIDKey{}).(string)
	_, err := tx.Exec(ctx, `
		INSERT INTO core.audit_log (actor_id, action, entity_type, entity_id, detail, request_id)
		VALUES ($1, $2, $3, $4, $5, nullif($6, ''))`, actor, action, entityType, entityID, detail, requestID)
	return err
}
