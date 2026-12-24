// Package settings ดูแลค่าที่ผู้ดูแลระบบตั้ง: พารามิเตอร์และตาราง TOA ที่ MD ต้องอนุมัติ (SRS 4.1 หมายเหตุ 9)
// ผู้ใช้ บทบาท ผู้อนุมัติทดแทน การมอบอำนาจ และการแจ้งเตือน
package settings

import (
	"ecms/backend/internal/approval"
	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/db"
)

const (
	docParameter = "CONTROL_PARAMETER"
	docToa       = "TOA_VERSION"
)

type Service struct {
	db        *db.DB
	approvals *approval.Service
}

func NewService(d *db.DB, a *approval.Service) *Service {
	s := &Service{db: d, approvals: a}
	a.Handle(docParameter, s.onParameterDecided)
	a.Handle(docToa, s.onToaDecided)
	return s
}

// isAdmin ใช้ซ่อนข้อมูลที่จำเป็นต่อผู้ดูแลระบบเท่านั้น และให้ปุ่มแก้ไข
func isAdmin(u *auth.User) bool { return u.Can("settings", "UPDATE") }
