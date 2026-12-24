// Package notify เขียนการแจ้งเตือนใน transaction เดียวกับเอกสาร
package notify

import (
	"context"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// User แจ้งผู้ใช้หนึ่งคน ผู้ใช้ระบบไม่มีกล่องแจ้งเตือนจึงถูกข้าม
func User(ctx context.Context, tx pgx.Tx, user uuid.UUID, kind, title, link string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO core.notifications (user_id, kind, title, link) SELECT id, $2, $3, $4 FROM iam.users WHERE id = $1 AND NOT is_system`, user, kind, title, link)
	return err
}

// ProjectPM แจ้ง PM ของโครงการ
func ProjectPM(ctx context.Context, tx pgx.Tx, project uuid.UUID, kind, title, link string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO core.notifications (user_id, kind, title, link) SELECT pm_id, $2, $3, $4 FROM project.projects WHERE id = $1 AND pm_id IS NOT NULL`, project, kind, title, link)
	return err
}

// Role แจ้งทุกคนที่ถือบทบาทระดับบริษัท
func Role(ctx context.Context, tx pgx.Tx, role, kind, title, link string) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO core.notifications (user_id, kind, title, link)
		SELECT u.id, $2, $3, $4 FROM iam.user_roles ur JOIN iam.users u ON u.id = ur.user_id AND u.status = 'ACTIVE' WHERE ur.role_code = $1`, role, kind, title, link)
	return err
}
