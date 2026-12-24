package app

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/inventory"
	"ecms/backend/internal/platform/db"
)

const (
	formwork   = "40000000-0000-0000-0000-000000000004" // คลัง HQ มี 500 ตร.ม. มูลค่า ตร.ม. ละ 1,000 บาท ค่าเช่าวันละ 10 บาท
	mason      = "90000000-0000-0000-0000-000000000001" // 75 บาทต่อชั่วโมง
	excavator  = "90000000-0000-0000-0000-000000000003" // 450 บาทต่อชั่วโมง
	unrated    = "90000000-0000-0000-0000-000000000004"
	equipments = "/api/v1/equipment-transfers/"
	losses     = "/api/v1/equipment-losses/"
)

var safety = user(22)

func day(offset int) string {
	today, _ := time.Parse(time.DateOnly, db.Today())
	return today.AddDate(0, 0, offset).Format(time.DateOnly)
}

func TestInspectionRules(t *testing.T) {
	e := setup(t)
	inspector, manager := e.login(qc, false), e.login(pm, false)
	body := m{"purpose": "MATERIAL_SPEC", "projectId": projectA, "wbsId": tiles, "description": "กระเบื้องล็อต 3", "result": "FAILED", "note": ""}
	inspector.invalid("POST", "/api/v1/inspections", body, "note")
	inspector.invalid("POST", "/api/v1/inspections", with(body, m{"purpose": "EQUIPMENT_RETURN", "note": "x"}), "purpose")
	inspector.invalid("POST", "/api/v1/inspections", with(body, m{"projectId": projectB, "note": "x"}), "projectId", "wbsId")
	e.login(siteEng, false).fails("POST", "/api/v1/inspections", body, 403, "FORBIDDEN")

	var d struct {
		document
		Photos []struct {
			ID       string
			Latitude *float64
		}
	}
	inspector.do("POST", "/api/v1/inspections", with(body, m{"note": "สีเพี้ยน"}), 201, &d)
	path := inspections + d.ID
	photo := path + "/photos/" + uuid.NewString()
	meta := photoMeta(nil)
	delete(meta, "taskId")
	if status, code := inspector.upload(photo, meta, jpeg); status != 204 {
		t.Fatalf("upload = %d %s", status, code)
	}
	if status, _ := manager.upload(path+"/photos/"+uuid.NewString(), meta, jpeg); status != 403 {
		t.Errorf("PM uploaded a photo: %d", status)
	}
	e.login(siteEng, false).do("GET", path, nil, 200, &d)
	if len(d.Photos) != 1 || d.Photos[0].Latitude != nil {
		t.Errorf("photos = %+v, want one without a position", d.Photos)
	}
	if status, _ := manager.send("GET", photo, nil, nil); status != 200 {
		t.Errorf("open photo = %d", status)
	}
	e.login(pmB, false).fails("GET", photo, nil, 404, "NOT_FOUND")

	inspector.submit(path, d.Version)
	if status, _ := inspector.send("DELETE", photo, nil, nil); status != 409 {
		t.Errorf("deleted a photo while pending: %d", status)
	}
	// PM ไม่รับผลตรวจ QC แก้แล้วส่งใหม่ได้
	equal(t, "rejected", manager.approve(path, "REJECTED").Status, "RETURNED")
	inspector.do("GET", path, nil, 200, &d)
	inspector.do("PUT", path, with(body, m{"note": "สีเพี้ยนทั้งล็อต", "version": d.Version}), 200, &d)
	inspector.submit(path, d.Version)
	equal(t, "failed", manager.approve(path, allApprove).Status, "NCR_OPEN")
}

func TestSafetyReport(t *testing.T) {
	e := setup(t)
	officer := e.login(safety, false)
	body := with(capture(time.Now()), m{"id": uuid.NewString(), "projectId": projectA, "reportDate": db.Today(), "location": "นั่งร้านโซน B", "riskLevel": "HIGH", "finding": "ไม่มีราวกันตก", "actionTaken": ""})
	var d struct {
		ID, Status string
		CanResolve bool
	}
	officer.invalid("POST", "/api/v1/safety-reports", with(body, m{"riskLevel": "สูง", "location": ""}), "location", "riskLevel")
	officer.do("POST", "/api/v1/safety-reports", body, 201, &d)
	officer.fails("POST", "/api/v1/safety-reports", body, 409, "ALREADY_SYNCED")
	equal(t, "PM notified", e.scalar(`SELECT count(*)::text FROM core.notifications WHERE user_id = $1 AND kind = 'SAFETY_HIGH_RISK'`, pm), "1")
	path := "/api/v1/safety-reports/" + d.ID
	e.login(pm, false).fails("POST", path+"/resolve", m{"actionTaken": "ติดราว"}, 403, "FORBIDDEN")
	e.login(pmB, false).fails("GET", path, nil, 404, "NOT_FOUND")
	officer.do("POST", path+"/resolve", m{"actionTaken": "ติดราวกันตกครบ"}, 200, &d)
	equal(t, "status", d.Status, "RESOLVED")
	officer.fails("POST", path+"/resolve", m{"actionTaken": "ซ้ำ"}, 409, "CHANGED")
}

func sheet(lines ...m) m {
	return m{"projectId": projectA, "workDate": day(-1), "note": "", "lines": lines}
}

func hours(worker, wbs, h string) m { return m{"workerId": worker, "wbsId": wbs, "hours": h} }

// ส่วนแรงงานของ TC-HR-026
func TestTimesheetCost(t *testing.T) {
	e := setup(t)
	spent := e.spent(projectA, tiles)
	boss := e.login(foreman, false)
	boss.invalid("POST", "/api/v1/timesheets", sheet(hours(mason, tiles, "14"), hours(mason, concrete, "11")), "lines.1.hours")

	type timesheet struct {
		document
		Cost *string
	}
	var d timesheet
	boss.do("POST", "/api/v1/timesheets", sheet(hours(mason, tiles, "8"), hours(excavator, tiles, "2.5")), 201, &d)
	path := "/api/v1/timesheets/" + d.ID
	// คนเดียวกันในวันเดียวกันรวมทุกใบต้องไม่เกิน 24 ชั่วโมง
	boss.invalid("POST", "/api/v1/timesheets", sheet(hours(mason, concrete, "16.5")), "lines.0.hours")
	boss.do("POST", "/api/v1/timesheets", sheet(hours(mason, concrete, "16")), 201, nil)

	var missing document
	boss.do("POST", "/api/v1/timesheets", sheet(hours(unrated, tiles, "8")), 201, &missing)
	boss.fails("POST", "/api/v1/timesheets/"+missing.ID+"/submit", m{"version": missing.Version}, 422, "NO_WAGE_RATE")

	boss.submit(path, d.Version)
	manager := e.login(pm, false)
	manager.approve(path, allApprove)
	equal(t, "buckets", spent(), "0/0/1725") // 8 x 75 + 2.5 x 450
	manager.do("GET", path, nil, 200, &d)
	equal(t, "cost", *d.Cost, "1725")

	// ไม่มีอัตราค่าจ้างหรือต้นทุนรายคนใน API ใด และหน้างานไม่เห็นแม้ยอดรวม
	for _, c := range []*client{boss, manager} {
		for _, p := range []string{path, "/api/v1/timesheets"} {
			_, b := c.send("GET", p, nil, nil)
			for _, secret := range []string{`"rate`, `"600"`, `"1125"`, `"hourly`} {
				if strings.Contains(string(b), secret) {
					t.Errorf("GET %s leaks %s", p, secret)
				}
			}
		}
	}
	_, b := boss.send("GET", path, nil, nil)
	var seen timesheet
	must(t, json.Unmarshal(b, &seen))
	if seen.Cost != nil {
		t.Error("foreman must not see labor cost")
	}
	var workers []map[string]any
	boss.do("GET", "/api/v1/workers", nil, 200, &workers)
	if len(workers) != 4 || len(workers[0]) != 4 {
		t.Errorf("workers = %v", workers)
	}
	var plain string
	must(t, e.owner.QueryRow(`SELECT encode(hourly_rate_enc, 'escape') FROM site.wage_rates WHERE worker_id = $1`, mason).Scan(&plain))
	if plain == "75" {
		t.Error("wage rate is stored in plain text")
	}
}

type equipment struct {
	document
	EstimatedRent *string
	Actions       []string
	Lines         []struct{ ID, Qty string }
}

type held struct {
	ID, Qty, Status, OnSiteFrom string
	Rent, RatePerDay, BookValue *string
}

func (c *client) holdings() (list []held) {
	c.env.t.Helper()
	c.do("GET", "/api/v1/equipment-holdings", nil, 200, &list)
	return list
}

func (c *client) receiveEquipment(path, on string, qty string) (d equipment) {
	c.env.t.Helper()
	c.do("GET", path, nil, 200, &d)
	c.do("POST", path+"/receive", m{"documentDate": on, "substituteReason": "", "version": d.Version, "lines": []m{{"lineId": d.Lines[0].ID, "qty": qty}}}, 200, &d)
	return d
}

// borrowed ยืมแบบเหล็กจากคลัง HQ และรับเข้าไซต์ในวันที่กำหนด
func (e *env) borrowed(qty, received, on string) (path string) {
	e.t.Helper()
	site, officer := e.login(siteEng, false), e.login(whsOfficer, false)
	var d equipment
	site.do("POST", "/api/v1/equipment-transfers", m{"kind": "HQ_TO_SITE", "projectId": projectA, "wbsId": tiles, "plannedReturnOn": day(30), "reason": "หล่อผนังชั้น 4", "lines": []m{{"itemId": formwork, "qty": qty}}}, 201, &d)
	if d.EstimatedRent != nil {
		e.t.Error("site engineer must not see rent")
	}
	path = equipments + d.ID
	site.submit(path, d.Version)
	e.approveAll(path)
	officer.do("GET", path, nil, 200, &d)
	officer.do("POST", path+"/ship", m{"documentDate": on, "version": d.Version}, 200, &d)
	site.do("GET", path, nil, 200, &d)
	site.fails("POST", path+"/receive", m{"documentDate": on, "substituteReason": "", "version": d.Version, "lines": []m{{"lineId": d.Lines[0].ID, "qty": received}}}, 403, "SOD_02")
	e.login(siteStore, false).receiveEquipment(path, on, received)
	return path
}

func (e *env) returned(holding, qty, sent string, passed bool) (path string) {
	e.t.Helper()
	site := e.login(siteEng, false)
	var d equipment
	site.do("POST", "/api/v1/equipment-transfers", m{"kind": "SITE_TO_HQ", "projectId": projectA, "reason": "ถอดแบบแล้ว", "lines": []m{{"holdingId": holding, "qty": qty}}}, 201, &d)
	path = equipments + d.ID
	site.fails("POST", path+"/ship", m{"documentDate": sent, "version": d.Version}, 422, "QC_REQUIRED")
	e.login(qc, false).do("POST", path+"/inspection", m{"passed": passed, "note": "แผ่นงอ 2 แผ่น", "version": d.Version}, 200, &d)
	if passed {
		site.do("POST", path+"/ship", m{"documentDate": sent, "version": d.Version}, 200, nil)
	}
	return path
}

func (e *env) accrue() int {
	e.t.Helper()
	n, err := inventory.NewService(e.db, approval.NewService(e.db)).AccrueRent(context.Background())
	must(e.t, err)
	return n
}

// TC-HR-026: แบบเหล็ก 100 ตร.ม. 15 วัน วันละ 10 บาท = 15,000 บาท ไม่นับวันที่คืน
func TestEquipmentRental(t *testing.T) {
	e := setup(t)
	spent := e.spent(projectA, tiles)
	e.borrowed("100", "100", day(-15))
	equal(t, "HQ stock", e.stockAt("HQ", formwork), "400/0/400000")
	equal(t, "buckets", spent(), "0/0/0")
	equal(t, "accrued", e.accrue(), 1)
	equal(t, "accrued twice", e.accrue(), 0)
	equal(t, "buckets", spent(), "0/0/15000")

	cost := e.login(costMgr, false).holdings()
	equal(t, "rent", *cost[0].Rent, "15000")
	mine := e.login(siteEng, false).holdings()
	if len(mine) != 1 || mine[0].Rent != nil || mine[0].RatePerDay != nil || mine[0].BookValue != nil {
		t.Errorf("foreman and engineer must not see rent: %+v", mine)
	}
	if list := e.login(pmB, false).holdings(); len(list) != 0 {
		t.Errorf("PM B sees %+v", list)
	}

	// คืนเมื่อ 2 วันก่อน แต่คิดค่าเช่าถึงเมื่อวานแล้ว ต้องคืนส่วนที่คิดเกิน
	path := e.returned(mine[0].ID, "40", day(-3), true)
	equal(t, "still renting", len(e.login(siteEng, false).holdings()), 2)
	d := e.login(whsOfficer, false).receiveEquipment(path, day(-2), "40")
	equal(t, "status", d.Status, "RECEIVED")
	equal(t, "buckets", spent(), "0/0/14200") // คืนค่าเช่า 40 x 10 x 2 วัน
	equal(t, "HQ stock", e.stockAt("HQ", formwork), "440/0/440000")
	equal(t, "in transit", e.stockAt("IN_TRANSIT", formwork), "0/0/0")
	equal(t, "consumable list", e.scalar(`SELECT count(*)::text FROM inventory.stock_transfer_orders WHERE stock_movement_type = 'CONSUMABLE'`), "0")
	e.login(whsOfficer, false).fails("GET", strings.Replace(path, "equipment-transfers", "transfers", 1), nil, 404, "NOT_FOUND")
}

func TestEquipmentLossAndShortage(t *testing.T) {
	e := setup(t)
	spent := e.spent(projectA, tiles)
	// ขาดตอนส่งออกเป็นของ HQ โครงการเช่าเฉพาะที่ได้รับ
	out := e.borrowed("100", "90", day(-10))
	var d equipment
	site := e.login(siteEng, false)
	site.do("GET", out, nil, 200, &d)
	equal(t, "outbound", d.Status, "DISCREPANCY_ON_HOLD")
	e.accrue()
	equal(t, "buckets", spent(), "0/0/9000")
	h := site.holdings()[0]
	equal(t, "holding", h.Qty, "90")

	// QC พบของชำรุด ต้องมีรายงานความเสียหายก่อนส่งคืน
	path := e.returned(h.ID, "50", day(-1), false)
	site.do("GET", path, nil, 200, &d)
	site.fails("POST", path+"/ship", m{"documentDate": day(-1), "version": d.Version}, 422, "DAMAGE_REPORT_REQUIRED")
	damage := m{"holdingId": h.ID, "kind": "DAMAGED", "qty": "2", "amount": "2000.01", "foundOn": day(-1), "reason": "แผ่นงอระหว่างถอดแบบ"}
	site.invalid("POST", "/api/v1/equipment-losses", damage, "amount")
	var l document
	site.do("POST", "/api/v1/equipment-losses", with(damage, m{"amount": "800"}), 201, &l)
	site.submit(losses+l.ID, l.Version).check(t, "PENDING_APPROVAL", "10A 1:สุรชัย มั่นคง 1:วิชัย เรืองเดช")
	e.approveAll(losses + l.ID)
	equal(t, "buckets", spent(), "0/0/9800")
	site.do("POST", path+"/ship", m{"documentDate": day(-1), "version": d.Version}, 200, nil)

	// HQ รับไม่ครบ ส่วนที่ขาดกลับมาอยู่ในทะเบียนไซต์พร้อมร่างรายงานสูญหาย
	e.login(whsOfficer, false).receiveEquipment(path, db.Today(), "45")
	equal(t, "HQ stock", e.stockAt("HQ", formwork), "445/0/445000")
	var list []struct {
		ID, Status, Kind, Qty string
		Version               int
	}
	site.do("GET", "/api/v1/equipment-losses", nil, 200, &list)
	equal(t, "auto draft", fmt.Sprintf("%d %s %s %s", len(list), list[0].Kind, list[0].Status, list[0].Qty), "2 LOST DRAFT 5")
	site.submit(losses+list[0].ID, list[0].Version)
	e.approveAll(losses + list[0].ID)
	equal(t, "buckets", spent(), "0/0/14800")
	equal(t, "excluded from POC", e.scalar(`SELECT sum(delta_actual)::float8::text FROM cost.budget_ledger WHERE exclude_from_poc`), "5800")
	equal(t, "register", e.scalar(`SELECT string_agg(status || ' ' || qty::float8, ', ' ORDER BY status) FROM inventory.equipment_holdings`), "LOST 5, ON_SITE 40, RETURNED 45")

	// สูญหายบางส่วนหยุดคิดค่าเช่าตั้งแต่วันที่พบ
	left := ""
	for _, x := range site.holdings() {
		if x.Status == "ON_SITE" {
			left = x.ID
		}
	}
	site.do("POST", "/api/v1/equipment-losses", m{"holdingId": left, "kind": "LOST", "qty": "10", "amount": "0", "foundOn": day(-2), "reason": "ถูกขโมย"}, 201, &l)
	site.submit(losses+l.ID, l.Version)
	e.approveAll(losses + l.ID)
	equal(t, "buckets", spent(), "0/0/24600") // +10,000 มูลค่าของ -200 ค่าเช่าสองวัน
}

func TestRentalRate(t *testing.T) {
	e := setup(t)
	keeper := e.login(whsMgr, true)
	body := m{"itemId": formwork, "depreciation": "8", "maintenance": "4", "effectiveFrom": db.Today()}
	keeper.invalid("POST", "/api/v1/rental-rates", with(body, m{"itemId": cement}), "itemId")
	keeper.invalid("POST", "/api/v1/rental-rates", with(body, m{"effectiveFrom": day(-1), "depreciation": "-1"}), "depreciation", "effectiveFrom")
	e.login(siteEng, false).fails("GET", "/api/v1/rental-rates", nil, 403, "FORBIDDEN")
	var d document
	keeper.do("POST", "/api/v1/rental-rates", body, 201, &d)
	path := "/api/v1/rental-rates/" + d.ID
	keeper.submit(path, d.Version)
	equal(t, "status", e.login(md, true).approve(path, allApprove).Status, "APPROVED")

	// อัตราเปลี่ยนกลางทาง คิดแยกช่วงและแยกเดือน
	exec(t, e, `UPDATE inventory.equipment_rental_rates SET effective_from = $2 WHERE id = $1`, d.ID, day(-5))
	spent := e.spent(projectA, tiles)
	e.borrowed("10", "10", day(-40))
	e.accrue()
	equal(t, "buckets", spent(), "0/0/4100") // 35 x 100 + 5 x 120
	if n := e.scalar(`SELECT count(*)::text FROM inventory.equipment_charges WHERE date_trunc('month', charged_from) <> date_trunc('month', charged_until - 1)`); n != "0" {
		t.Errorf("%s charges cross a month", n)
	}
}
