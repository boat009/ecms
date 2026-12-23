// Package idem ทำให้คำสั่งสร้างเอกสารที่ส่งซ้ำด้วย Idempotency-Key เดิมได้เอกสารเดิม
package idem

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"ecms/backend/internal/platform/httpx"
)

// Create เรียก create ครั้งเดียวต่อ key ถ้าเคยสำเร็จแล้วจะคืน id เดิม ทำงานใน transaction ของผู้เรียก
func Create(ctx context.Context, tx pgx.Tx, r *http.Request, user uuid.UUID, input any, create func() (uuid.UUID, error)) (uuid.UUID, error) {
	key := r.Header.Get("Idempotency-Key")
	if key == "" || len(key) > 100 {
		return uuid.Nil, httpx.NewError(http.StatusBadRequest, "IDEMPOTENCY_KEY", "ต้องส่ง header Idempotency-Key")
	}
	body, err := json.Marshal(input)
	if err != nil {
		return uuid.Nil, err
	}
	hash := sha256.Sum256(append([]byte(r.Pattern+"\n"), body...))

	tag, err := tx.Exec(ctx, `INSERT INTO core.idempotency_keys (user_id, key, request_hash) VALUES ($1, $2, $3) ON CONFLICT DO NOTHING`, user, key, hash[:])
	if err != nil {
		return uuid.Nil, err
	}
	var id uuid.UUID
	if tag.RowsAffected() == 0 {
		var same bool
		if err := tx.QueryRow(ctx, `SELECT resource_id, request_hash = $3 FROM core.idempotency_keys WHERE user_id = $1 AND key = $2`, user, key, hash[:]).Scan(&id, &same); err != nil {
			return uuid.Nil, err
		}
		if !same {
			return uuid.Nil, httpx.NewError(http.StatusConflict, "IDEMPOTENCY_KEY", "Idempotency-Key นี้ใช้กับข้อมูลชุดอื่นไปแล้ว")
		}
		return id, nil
	}
	if id, err = create(); err != nil {
		return uuid.Nil, err
	}
	_, err = tx.Exec(ctx, `UPDATE core.idempotency_keys SET resource_id = $3 WHERE user_id = $1 AND key = $2`, user, key, id)
	return id, err
}
