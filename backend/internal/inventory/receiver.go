package inventory

import (
	"net/http"
	"strings"

	"github.com/google/uuid"

	"ecms/backend/internal/auth"
	"ecms/backend/internal/platform/httpx"
)

var errSoD02 = httpx.NewError(http.StatusForbidden, "SOD_02", "ผู้สร้างใบขอซื้อหรือใบเบิกตรวจรับของใบเดียวกันไม่ได้")

// Receiver บอกว่าผู้ใช้ตรวจรับของเข้าคลังนี้ได้หรือไม่ substitute เป็นจริงเมื่อเป็นผู้รับแทนตามทางเลือกสำรองของ SOD-02
func Receiver(u *auth.User, project *uuid.UUID) (allowed, substitute bool) {
	normal, backup := []string{"SITE_STORE", "SITE_ENGINEER", "FOREMAN"}, []string{"QC_ENGINEER", "PM"}
	if project == nil {
		normal, backup = []string{"WAREHOUSE_OFFICER"}, []string{"WAREHOUSE_MANAGER"}
	} else if !u.Scope.Includes(*project) {
		return false, false
	}
	if u.HasRole(normal...) {
		return true, false
	}
	return u.HasRole(backup...), true
}

// CheckReceiver บังคับกฎผู้รับของ คืน true เมื่อต้องบันทึกเป็นการรับแทน ผู้รับแทนต้องให้เหตุผล
func CheckReceiver(u *auth.User, project *uuid.UUID, requester uuid.UUID, reason string) (substitute bool, err error) {
	allowed, substitute := Receiver(u, project)
	switch {
	case !allowed:
		return false, httpx.ErrForbidden
	case requester == u.ID:
		return false, errSoD02
	case substitute && strings.TrimSpace(reason) == "":
		return false, httpx.Invalid(map[string]string{"substituteReason": "โปรดระบุเหตุผลที่รับของแทน"})
	}
	return substitute, nil
}
