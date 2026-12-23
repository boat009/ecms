package approval

import (
	"errors"
	"slices"

	"github.com/google/uuid"
)

// RuleSlot คือช่องผู้อนุมัติหนึ่งช่องตามตาราง TOA
type RuleSlot struct {
	Step        int16
	Role        string
	Destination bool // ใช้ PM ของโครงการปลายทาง (TOA #28)
}

type Slot struct {
	Step   int16
	Role   string
	UserID uuid.UUID
	Reason string
}

const (
	ReasonPrimary   = "PRIMARY"
	ReasonAlternate = "ALTERNATE"
	ReasonNextLevel = "NEXT_LEVEL"
	ReasonSLA       = "SLA_ESCALATED"
)

type roleUser struct {
	role string
	user uuid.UUID
}

// Directory คือผู้อนุมัติที่ใช้งานอยู่ ณ เวลาส่งเอกสาร
type Directory struct {
	Primary       map[string]uuid.UUID     // บทบาทที่ดูทั้งบริษัท
	ProjectLead   map[string]uuid.UUID     // PM และ SENIOR_PM ของโครงการต้นทาง
	DestinationPM uuid.UUID                // PM ของโครงการปลายทาง
	Alternates    map[roleUser][]uuid.UUID // เรียงตาม priority
	NextRole      map[string]string
	Active        map[uuid.UUID]bool
}

var ErrNoApprover = errors.New("no eligible approver")

// Route เลือกผู้อนุมัติของทุกช่องตาม SRS 6.2 ข้อ 1
//
// ช่องที่ชนกับผู้สร้างหรือผู้อนุมัติช่องอื่น จะไปหาผู้อนุมัติทดแทนระดับเดียวกันก่อน แล้วจึงขึ้นระดับถัดไป
// ช่องที่ผู้อนุมัติหลักว่างอยู่ได้เลือกก่อน เพื่อไม่ให้ช่องที่ต้องหาคนแทนไปแย่งผู้อนุมัติหลักของช่องอื่น
func Route(rule []RuleSlot, dir Directory, creator uuid.UUID, forbidden []string) ([]Slot, error) {
	used := map[uuid.UUID]bool{creator: true}
	slots := make([]Slot, len(rule))
	var conflicted []int

	for i, rs := range rule {
		if id, ok := dir.primary(rs.Role, rs.Destination); ok && dir.Active[id] && !used[id] {
			used[id] = true
			slots[i] = Slot{Step: rs.Step, Role: rs.Role, UserID: id, Reason: ReasonPrimary}
			continue
		}
		conflicted = append(conflicted, i)
	}
	for _, i := range conflicted {
		rs := rule[i]
		id, reason, ok := dir.substitute(rs.Role, rs.Destination, used, forbidden)
		if !ok {
			return nil, ErrNoApprover
		}
		used[id] = true
		slots[i] = Slot{Step: rs.Step, Role: rs.Role, UserID: id, Reason: reason}
	}
	return slots, nil
}

func (d Directory) primary(role string, destination bool) (uuid.UUID, bool) {
	if destination {
		return d.DestinationPM, d.DestinationPM != uuid.Nil
	}
	if id, ok := d.ProjectLead[role]; ok {
		return id, true
	}
	id, ok := d.Primary[role]
	return id, ok
}

func (d Directory) substitute(role string, destination bool, used map[uuid.UUID]bool, forbidden []string) (uuid.UUID, string, bool) {
	reason := ReasonAlternate
	for role != "" {
		main, found := d.primary(role, destination)
		if !slices.Contains(forbidden, role) {
			if found && reason == ReasonNextLevel && d.Active[main] && !used[main] {
				return main, reason, true
			}
			for _, id := range d.Alternates[roleUser{role, main}] {
				if d.Active[id] && !used[id] {
					return id, reason, true
				}
			}
		}
		role, destination, reason = d.NextRole[role], false, ReasonNextLevel
	}
	return uuid.Nil, "", false
}
