package approval

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

var (
	md, coMD, cfo, spm, spm2, pm, pmB, whm, acm, ccm = uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New(), uuid.New()
	site                                             = uuid.New()
)

func directory() Directory {
	active := map[uuid.UUID]bool{}
	for _, id := range []uuid.UUID{md, coMD, cfo, spm, spm2, pm, pmB, whm, acm, ccm, site} {
		active[id] = true
	}
	return Directory{
		Primary:       map[string]uuid.UUID{"MD": md, "CFO": cfo, "SENIOR_PM": spm, "WAREHOUSE_MANAGER": whm, "ACCOUNTING_MANAGER": acm, "COST_CONTROL_MANAGER": ccm},
		ProjectLead:   map[string]uuid.UUID{"PM": pm, "SENIOR_PM": spm},
		DestinationPM: pmB,
		Alternates:    map[roleUser][]uuid.UUID{{"MD", md}: {coMD}, {"SENIOR_PM", spm}: {spm2}},
		NextRole:      map[string]string{"PM": "SENIOR_PM", "SENIOR_PM": "MD", "CFO": "MD", "WAREHOUSE_MANAGER": "CFO", "ACCOUNTING_MANAGER": "CFO", "COST_CONTROL_MANAGER": "MD"},
		Active:        active,
	}
}

func rule(roles ...string) []RuleSlot {
	out := make([]RuleSlot, len(roles))
	for i, r := range roles {
		out[i] = RuleSlot{Step: int16(i + 1), Role: r}
	}
	return out
}

func TestRoute(t *testing.T) {
	type want struct {
		user   uuid.UUID
		reason string
	}
	cases := []struct {
		name      string
		rule      []RuleSlot
		creator   uuid.UUID
		forbidden []string
		change    func(*Directory)
		want      []want
		err       error
	}{
		{name: "ผู้อนุมัติหลักครบทุกช่อง", rule: rule("PM", "SENIOR_PM", "MD"), creator: site,
			want: []want{{pm, ReasonPrimary}, {spm, ReasonPrimary}, {md, ReasonPrimary}}},
		{name: "TC-CNT-002 Senior PM สร้างสัญญาเอง ส่ง alternate", rule: rule("SENIOR_PM", "ACCOUNTING_MANAGER"), creator: spm,
			want: []want{{spm2, ReasonAlternate}, {acm, ReasonPrimary}}},
		{name: "PM สร้าง petty cash เอง ส่ง Senior PM", rule: rule("PM"), creator: pm,
			want: []want{{spm, ReasonNextLevel}}},
		{name: "PM สร้างเอง และ Senior PM มีช่องของตัวเองอยู่แล้ว", rule: rule("PM", "SENIOR_PM"), creator: pm,
			want: []want{{spm2, ReasonNextLevel}, {spm, ReasonPrimary}}},
		{name: "Senior PM คุมโครงการเองในฐานะ PM", rule: rule("PM", "SENIOR_PM", "MD"), creator: site,
			change: func(d *Directory) { d.ProjectLead["PM"] = spm },
			want:   []want{{spm, ReasonPrimary}, {spm2, ReasonAlternate}, {md, ReasonPrimary}}},
		{name: "TC-CTL-029 MD สร้างเอง ส่ง Co-MD", rule: rule("MD"), creator: md,
			want: []want{{coMD, ReasonAlternate}}},
		{name: "ไม่มี alternate ขึ้นระดับถัดไป", rule: rule("COST_CONTROL_MANAGER"), creator: ccm,
			want: []want{{md, ReasonNextLevel}}},
		{name: "ผู้อนุมัติถูกระงับบัญชี", rule: rule("SENIOR_PM"), creator: site,
			change: func(d *Directory) { d.Active[spm] = false },
			want:   []want{{spm2, ReasonAlternate}}},
		{name: "TOA 28 ใช้ PM สองไซต์", rule: []RuleSlot{{1, "PM", false}, {1, "PM", true}, {1, "COST_CONTROL_MANAGER", false}}, creator: site,
			want: []want{{pm, ReasonPrimary}, {pmB, ReasonPrimary}, {ccm, ReasonPrimary}}},
		{name: "SOD-03 MD แทน CFO ใน Vendor ไม่ได้", rule: rule("CFO"), creator: cfo, forbidden: []string{"MD"}, err: ErrNoApprover},
		{name: "SOD-00 ไม่มีใครแทน MD ได้", rule: rule("MD"), creator: md,
			change: func(d *Directory) { d.Active[coMD] = false }, err: ErrNoApprover},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := directory()
			if c.change != nil {
				c.change(&d)
			}
			got, err := Route(c.rule, d, c.creator, c.forbidden)
			if !errors.Is(err, c.err) {
				t.Fatalf("err = %v, want %v", err, c.err)
			}
			if len(got) != len(c.want) {
				t.Fatalf("got %d slots, want %d", len(got), len(c.want))
			}
			for i, w := range c.want {
				if got[i].UserID != w.user || got[i].Reason != w.reason {
					t.Errorf("slot %d (%s) = %v %s, want %v %s", i, got[i].Role, got[i].UserID, got[i].Reason, w.user, w.reason)
				}
			}
		})
	}
}
