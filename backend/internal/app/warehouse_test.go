package app

import (
	"context"
	"fmt"
	"testing"
	"time"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/inventory"
	"ecms/backend/internal/platform/db"
)

func mrBody(project, wbs string, qty int) m {
	return m{"projectId": project, "wbsId": wbs, "purpose": "งานก่อฉาบ", "neededBy": later, "lines": []m{{"itemId": cement, "qty": fmt.Sprint(qty)}}}
}

type stockDoc struct {
	document
	TransferID string
	Actions    []string
	Inspection *string
}

func (c *client) stock(path string) (d stockDoc) {
	c.env.t.Helper()
	c.do("GET", path, nil, 200, &d)
	return d
}

// reservedMR เบิกปูนจากคลัง HQ จนอนุมัติและจองแล้ว
func (e *env) reservedMR(qty int) (path string) {
	e.t.Helper()
	store := e.login(siteStore, false)
	var d document
	store.do("POST", "/api/v1/material-requisitions", mrBody(projectA, tiles, qty), 201, &d)
	path = "/api/v1/material-requisitions/" + d.ID
	store.submit(path, d.Version)
	e.approveAll(path)
	equal(e.t, "MR", store.stock(path).Status, "APPROVED_RESERVED")
	return path
}

// shippedMR จัดส่งด้วยค่าขนส่ง 500 บาท คืน path ของใบเบิกและใบโอน
func (e *env) shippedMR(qty int) (mr, sto string) {
	e.t.Helper()
	mr = e.reservedMR(qty)
	officer := e.login(whsOfficer, false)
	var d stockDoc
	officer.do("POST", mr+"/ship", m{"freight": "500", "documentDate": db.Today(), "version": officer.stock(mr).Version}, 200, &d)
	equal(e.t, "MR", d.Status, "SHIPPED")
	return mr, "/api/v1/transfers/" + d.TransferID
}

func (c *client) receive(path string, item string, qty string, changes m) stockDoc {
	c.env.t.Helper()
	var d stockDoc
	c.do("POST", path+"/receive", with(m{"documentDate": db.Today(), "substituteReason": "", "version": c.stock(path).Version, "lines": []m{{"itemId": item, "qty": qty}}}, changes), 200, &d)
	return d
}

func (e *env) stockAt(kind, item string) string {
	return e.scalar(`SELECT coalesce(sum(b.on_hand), 0)::float8 || '/' || coalesce(sum(b.reserved), 0)::float8 || '/' || coalesce(sum(b.total_value), 0)::float8
		FROM inventory.stock_balances b JOIN inventory.warehouses w ON w.id = b.warehouse_id
		WHERE b.item_id = $2 AND CASE WHEN $1 LIKE '3%' THEN w.project_id::text = $1 ELSE w.kind = $1 END`, kind, item)
}

func issueBody(project, wbs, item, qty string) m {
	return m{"projectId": project, "wbsId": wbs, "documentDate": db.Today(), "issuedTo": "ช่างสมชาย", "lines": []m{{"itemId": item, "qty": qty}}}
}

// TC-WHS-014 ตามตัวเลขใน SRS FR-3.7
func TestMaterialRequisitionFlow(t *testing.T) {
	e := setup(t)
	spent := e.spent(projectA, tiles)
	store := e.login(siteStore, false)

	var over document
	store.do("POST", "/api/v1/material-requisitions", mrBody(projectA, tiles, 501), 201, &over)
	store.invalid("POST", "/api/v1/material-requisitions/"+over.ID+"/submit", m{"version": over.Version}, "lines.0.qty")

	var d stockDoc
	store.do("POST", "/api/v1/material-requisitions", mrBody(projectA, tiles, 100), 201, &d)
	mr := "/api/v1/material-requisitions/" + d.ID
	store.submit(mr, d.Version).check(t, "PENDING_APPROVAL", "24A 1:กิตติ ชัยวงศ์ 2:ประเสริฐ คลังทอง")
	e.approveAll(mr)
	equal(t, "after approval", spent(), "12000/0/0")
	equal(t, "HQ stock", e.stockAt("HQ", cement), "500/100/60000")

	officer := e.login(whsOfficer, false)
	store.fails("POST", mr+"/ship", m{"freight": "0", "documentDate": db.Today(), "version": 1}, 403, "FORBIDDEN")
	officer.do("POST", mr+"/ship", m{"freight": "500", "documentDate": db.Today(), "version": officer.stock(mr).Version}, 200, &d)
	equal(t, "after shipping", spent(), "12000/0/0")
	equal(t, "HQ stock", e.stockAt("HQ", cement), "400/0/48000")
	equal(t, "in transit", e.stockAt("IN_TRANSIT", cement), "100/0/12500")
	var transit []struct{ Qty string }
	officer.do("GET", "/api/v1/transfers/in-transit", nil, 200, &transit)
	if len(transit) != 1 || transit[0].Qty != "100" {
		t.Fatalf("in transit = %+v", transit)
	}

	sto := "/api/v1/transfers/" + d.TransferID
	store.fails("POST", sto+"/receive", m{"documentDate": db.Today(), "version": store.stock(sto).Version, "lines": []m{{"itemId": cement, "qty": "100"}}}, 403, "SOD_02")
	equal(t, "transfer", e.login(siteEng, false).receive(sto, cement, "100", nil).Status, "RECEIVED")
	equal(t, "after receipt", spent(), "0/12500/0")
	equal(t, "in transit", e.stockAt("IN_TRANSIT", cement), "0/0/0")

	store.invalid("POST", "/api/v1/material-issues", issueBody(projectA, tiles, cement, "101"), "lines.0.qty")
	store.invalid("POST", "/api/v1/material-issues", issueBody(projectA, concrete, cement, "1"), "lines.0.qty") // ของผูกกับ WBS ที่เบิกมา
	var issue struct{ Value *string }
	store.do("POST", "/api/v1/material-issues", issueBody(projectA, tiles, cement, "100"), 201, &issue)
	if issue.Value != nil {
		t.Error("site store must not see cost")
	}
	equal(t, "after issue", spent(), "0/0/12500")
	equal(t, "MR", store.stock(mr).Status, "RECEIVED")
}

// TC-WHS-014: เกินกำหนดยังไม่ Ship และยกเลิก ต้องคืนทั้งของและ Committed
func TestReservationRelease(t *testing.T) {
	e := setup(t)
	spent := e.spent(projectA, tiles)
	mr := e.reservedMR(100)
	stock := inventory.NewService(e.db, approval.NewService(e.db))
	release := func() int {
		n, err := stock.ReleaseExpired(context.Background())
		must(t, err)
		return n
	}
	equal(t, "before expiry", release(), 0)
	exec(t, e, `UPDATE inventory.stock_reservations SET expires_at = now()`)
	equal(t, "after expiry", release(), 1)
	equal(t, "again", release(), 0)
	store := e.login(siteStore, false)
	equal(t, "MR", store.stock(mr).Status, "AUTO_RELEASED")
	equal(t, "buckets", spent(), "0/0/0")
	equal(t, "HQ stock", e.stockAt("HQ", cement), "500/0/60000")

	mr = e.reservedMR(50)
	e.login(pmB, false).fails("POST", mr+"/cancel", m{"version": store.stock(mr).Version}, 404, "NOT_FOUND")     // ไม่ได้อยู่ในโครงการ
	e.login(foreman, false).fails("POST", mr+"/cancel", m{"version": store.stock(mr).Version}, 403, "FORBIDDEN") // อยู่ในโครงการ แต่ไม่ใช่ผู้ขอหรือ PM
	store.do("POST", mr+"/cancel", m{"version": store.stock(mr).Version}, 200, nil)
	equal(t, "buckets", spent(), "0/0/0")
	equal(t, "HQ stock", e.stockAt("HQ", cement), "500/0/60000")
}

// TC-WHS-015
func TestTransferDiscrepancyWriteOff(t *testing.T) {
	e := setup(t)
	spent := e.spent(projectA, tiles)
	mr, sto := e.shippedMR(100)
	d := e.login(siteEng, false).receive(sto, cement, "95", nil)
	equal(t, "transfer", d.Status, "DISCREPANCY_ON_HOLD")
	equal(t, "buckets", spent(), "0/11875/0")
	equal(t, "in transit", e.stockAt("IN_TRANSIT", cement), "5/0/625")

	var list []struct{ ID, MissingQty string }
	manager, officer := e.login(whsMgr, true), e.login(whsOfficer, false)
	officer.do("GET", "/api/v1/transfers/discrepancies", nil, 200, &list)
	if len(list) != 1 || list[0].MissingQty != "5" {
		t.Fatalf("queue = %+v", list)
	}
	body := m{"kind": "WRITE_OFF", "discrepancyId": list[0].ID, "reason": "ของหายระหว่างส่ง", "documentDate": db.Today()}
	manager.fails("POST", "/api/v1/stock-adjustments", body, 403, "FORBIDDEN")
	var a document
	officer.do("POST", "/api/v1/stock-adjustments", body, 201, &a)
	officer.invalid("POST", "/api/v1/stock-adjustments", body, "discrepancyId")
	path := "/api/v1/stock-adjustments/" + a.ID
	officer.submit(path, a.Version).check(t, "PENDING_APPROVAL", "19B 1:วรรณา บัญชา 1:ศิริพร ตั้งมั่น")
	e.approveAll(path)
	equal(t, "in transit", e.stockAt("IN_TRANSIT", cement), "0/0/0")
	equal(t, "buckets", spent(), "0/11875/0")
	equal(t, "MR", officer.stock(mr).Status, "RECEIVED")
	var transit []struct{ Qty string }
	officer.do("GET", "/api/v1/transfers/in-transit", nil, 200, &transit)
	equal(t, "in-transit rows", len(transit), 0)
}

func transferBody(kind, qty string, changes m) m {
	return with(m{"kind": kind, "fromProjectId": projectA, "fromWbsId": tiles, "reason": "ของเหลือ", "lines": []m{{"itemId": cement, "qty": qty}}}, changes)
}

// TC-WHS-016
func TestReturnToCentralWarehouse(t *testing.T) {
	e := setup(t)
	_, in := e.shippedMR(100)
	eng := e.login(siteEng, false)
	eng.receive(in, cement, "100", nil)
	spent := e.spent(projectA, tiles)

	var d stockDoc
	store := e.login(siteStore, false)
	store.do("POST", "/api/v1/transfers", transferBody("SITE_TO_HQ", "40", nil), 201, &d)
	path := "/api/v1/transfers/" + d.ID
	store.fails("POST", path+"/submit", m{"version": d.Version}, 422, "QC_REQUIRED")
	store.fails("POST", path+"/inspection", m{"passed": true, "version": d.Version}, 403, "FORBIDDEN")
	inspector := e.login(qc, false)
	inspector.do("POST", path+"/inspection", m{"passed": false, "note": "ถุงแตก", "version": d.Version}, 200, &d)
	store.fails("POST", path+"/submit", m{"version": d.Version}, 422, "QC_REQUIRED")
	store.do("PUT", path, transferBody("SITE_TO_HQ", "30", m{"version": d.Version}), 200, &d)
	inspector.do("POST", path+"/inspection", m{"passed": true, "note": "", "version": d.Version}, 200, &d)
	store.submit(path, d.Version).check(t, "PENDING_APPROVAL", "27 1:กิตติ ชัยวงศ์ 2:สุรชัย มั่นคง 2:ประเสริฐ คลังทอง")
	e.approveAll(path)
	store.do("POST", path+"/ship", m{"freight": "0", "documentDate": db.Today(), "version": store.stock(path).Version}, 200, nil)
	equal(t, "buckets", spent(), "0/-3750/0") // คืนงบให้โครงการเมื่อของออกจากไซต์
	e.login(whsOfficer, false).receive(path, cement, "30", nil)
	equal(t, "HQ stock", e.stockAt("HQ", cement), "430/0/51750")
}

// TC-WHS-017
func TestSiteToSiteTransfer(t *testing.T) {
	e := setup(t)
	_, in := e.shippedMR(100)
	eng := e.login(siteEng, false)
	eng.receive(in, cement, "100", nil)
	from, to := e.spent(projectA, tiles), e.spent(projectB, concrete)
	control := func() string { return e.scalar(`SELECT sum(control_budget)::text FROM cost.project_budgets`) }
	before := control()

	body := transferBody("SITE_TO_SITE", "60", m{"toProjectId": projectB, "toWbsId": concrete})
	eng.invalid("POST", "/api/v1/transfers", with(body, m{"toWbsId": tiles}), "toWbsId")
	var d, rival stockDoc
	eng.do("POST", "/api/v1/transfers", body, 201, &d)
	eng.do("POST", "/api/v1/transfers", body, 201, &rival)
	path, second := "/api/v1/transfers/"+d.ID, "/api/v1/transfers/"+rival.ID
	eng.submit(path, d.Version).check(t, "PENDING_APPROVAL", "28 1:สุรชัย มั่นคง 1:กิตติ ชัยวงศ์ 1:มาลี ภูผา")
	eng.submit(second, rival.Version)
	e.approveAll(path)
	equal(t, "source", from(), "0/0/0")
	equal(t, "destination", to(), "7500/0/0")

	// ใบที่สองอนุมัติไม่ได้ เพราะของเหลือพร้อมโอน 40
	e.login(pm, true).approve(second, "APPROVED")
	e.login(pmB, true).approve(second, "APPROVED")
	last := e.login(costMgr, true)
	last.fails("POST", "/api/v1/approvals/"+last.stock(second).Route.ID+"/decision", m{"decision": "APPROVED"}, 409, "INSUFFICIENT_STOCK")

	eng.do("POST", path+"/ship", m{"freight": "100", "documentDate": db.Today(), "version": eng.stock(path).Version}, 200, nil)
	equal(t, "source", from(), "0/-7500/0")
	manager := e.login(pmB, false)
	manager.invalid("POST", path+"/receive", m{"documentDate": db.Today(), "version": manager.stock(path).Version, "lines": []m{{"itemId": cement, "qty": "60"}}}, "substituteReason")
	manager.receive(path, cement, "60", m{"substituteReason": "ไซต์ยังไม่มีสโตร์"})
	equal(t, "destination", to(), "0/7600/0")
	equal(t, "control budget", control(), before)
	e.login(siteStore, false).do("GET", path, nil, 200, nil)
}

// TC-WHS-017: ส่งพร้อมกันเกินยอดพร้อมจ่าย ผู้อนุมัติใบหลังถูกบล็อก
func TestAvailableStockIsNotReservedTwice(t *testing.T) {
	e := setup(t)
	store := e.login(siteStore, false)
	var a, b document
	store.do("POST", "/api/v1/material-requisitions", mrBody(projectA, tiles, 300), 201, &a)
	store.do("POST", "/api/v1/material-requisitions", mrBody(projectA, concrete, 300), 201, &b)
	first, second := "/api/v1/material-requisitions/"+a.ID, "/api/v1/material-requisitions/"+b.ID
	store.submit(first, a.Version)
	store.submit(second, b.Version)
	e.approveAll(first)
	e.login(pm, true).approve(second, "APPROVED")
	last := e.login(whsMgr, true)
	last.fails("POST", "/api/v1/approvals/"+last.stock(second).Route.ID+"/decision", m{"decision": "APPROVED"}, 409, "INSUFFICIENT_STOCK")
}

func TestMROverBudget(t *testing.T) {
	e := setup(t)
	store := e.login(siteStore, false)
	var d document
	store.do("POST", "/api/v1/material-requisitions", mrBody(projectA, rebar, 100), 201, &d) // 12,000 งบเหลือ 10,000
	store.submit("/api/v1/material-requisitions/"+d.ID, d.Version).check(t, "PENDING_APPROVAL", "2A 1:กิตติ ชัยวงศ์ 2:สุรชัย มั่นคง 2:วิชัย เรืองเดช")
}

type count struct {
	document
	Actions []string
	Lines   []struct {
		ItemID                            string
		CountedQty, SystemQty, Difference *string
	}
}

// TC-ACC-012: ผู้นับไม่เห็นยอดในระบบ ของขาดตัดด้วย TOA #19A และไม่นับใน POC
func TestBlindCount(t *testing.T) {
	e := setup(t)
	_, in := e.shippedMR(100)
	eng, store, witness := e.login(siteEng, false), e.login(siteStore, false), e.login(accountant, false)
	eng.receive(in, cement, "100", nil)
	house := e.scalar(`SELECT id FROM inventory.warehouses WHERE project_id = $1`, projectA)
	spent := e.spent(projectA, tiles)

	store.invalid("POST", "/api/v1/stock-counts", m{"warehouseId": house, "witnessId": siteEng}, "witnessId")
	var n count
	store.do("POST", "/api/v1/stock-counts", m{"warehouseId": house, "witnessId": accountant}, 201, &n)
	path := "/api/v1/stock-counts/" + n.ID
	for _, c := range []*client{store, witness, eng} {
		c.do("GET", path, nil, 200, &n)
		if n.Lines[0].SystemQty != nil || n.Lines[0].Difference != nil {
			t.Fatal("system quantity leaked before submit")
		}
	}
	var rows []struct{ OnHand, Value *string }
	store.do("GET", "/api/v1/stock?warehouseId="+house, nil, 200, &rows)
	if len(rows) != 1 || rows[0].OnHand != nil {
		t.Fatalf("stock list leaks the balance: %+v", rows)
	}
	var moves []struct{ Qty string }
	store.do("GET", "/api/v1/stock/movements?warehouseId="+house+"&itemId="+cement, nil, 200, &moves)
	equal(t, "movements shown", len(moves), 0)
	eng.fails("POST", "/api/v1/material-issues", issueBody(projectA, tiles, cement, "1"), 409, "COUNT_IN_PROGRESS")

	store.do("GET", path, nil, 200, &n)
	store.invalid("PUT", path, m{"lines": []m{}, "submit": true, "version": n.Version}, "lines")
	store.do("PUT", path, m{"lines": []m{{"itemId": cement, "countedQty": "98"}}, "submit": true, "version": n.Version}, 200, &n)
	if n.Lines[0].Difference == nil || *n.Lines[0].Difference != "-2" {
		t.Fatalf("count = %+v", n.Lines)
	}
	store.fails("POST", path+"/confirm", m{"version": n.Version}, 403, "FORBIDDEN")
	witness.do("POST", path+"/confirm", m{"version": n.Version}, 200, &n)
	equal(t, "count", n.Status, "RECONCILED")

	var a document
	store.do("POST", "/api/v1/stock-adjustments", m{"kind": "WRITE_OFF", "warehouseId": house, "itemId": cement, "wbsId": tiles, "qty": "2", "countId": n.ID, "reason": "นับขาด", "documentDate": db.Today()}, 201, &a)
	adj := "/api/v1/stock-adjustments/" + a.ID
	store.submit(adj, a.Version).check(t, "PENDING_APPROVAL", "19A 1:สุรชัย มั่นคง 1:วิชัย เรืองเดช")
	e.approveAll(adj)
	equal(t, "buckets", spent(), "0/-250/250")
	equal(t, "excluded from POC", e.scalar(`SELECT sum(delta_actual)::float8::text FROM cost.budget_ledger WHERE exclude_from_poc`), "250")
}

// TC-ACC-012 / TOA #29
func TestWriteDown(t *testing.T) {
	e := setup(t)
	acc := e.login(accountant, false)
	house := e.scalar(`SELECT id FROM inventory.warehouses WHERE kind = 'HQ'`)
	body := m{"kind": "WRITE_DOWN", "warehouseId": house, "itemId": cement, "amount": "5000", "reason": "ค้างนาน", "documentDate": db.Today()}
	acc.invalid("POST", "/api/v1/stock-adjustments", with(body, m{"amount": "60001"}), "amount")
	acc.invalid("POST", "/api/v1/stock-adjustments", with(body, m{"kind": "WRITE_DOWN_REVERSAL"}), "amount")
	e.login(whsOfficer, false).fails("POST", "/api/v1/stock-adjustments", body, 403, "FORBIDDEN")
	var a document
	acc.do("POST", "/api/v1/stock-adjustments", body, 201, &a)
	path := "/api/v1/stock-adjustments/" + a.ID
	acc.submit(path, a.Version).check(t, "PENDING_APPROVAL", "29 1:วรรณา บัญชา 1:ศิริพร ตั้งมั่น")
	e.approveAll(path)
	equal(t, "HQ stock", e.stockAt("HQ", cement), "500/0/60000")

	var rows []struct {
		ItemID, Allowance string
		Buckets           []string
	}
	acc.do("GET", "/api/v1/stock/aging", nil, 200, &rows)
	age := int(time.Since(time.Date(2026, 6, 1, 0, 0, 0, 0, db.Bangkok)).Hours() / 24) // วันที่ของยอดยกมา
	bucket := 0
	for _, limit := range []int{90, 180, 365} {
		if age > limit {
			bucket++
		}
	}
	for _, r := range rows {
		if r.ItemID == cement && (r.Allowance != "5000" || r.Buckets[bucket] != "500") {
			t.Errorf("aging = %+v", r)
		}
	}
	e.login(whsOfficer, false).fails("GET", "/api/v1/stock/aging", nil, 403, "FORBIDDEN")
}

func TestReorderLevel(t *testing.T) {
	e := setup(t)
	officer := e.login(whsOfficer, false)
	officer.invalid("PUT", "/api/v1/stock/reorder-level", m{"itemId": steel, "reorderPoint": "10", "reorderQty": nil}, "reorderQty")
	officer.do("PUT", "/api/v1/stock/reorder-level", m{"itemId": steel, "reorderPoint": "10", "reorderQty": "50"}, 204, nil)
	e.login(siteStore, false).fails("PUT", "/api/v1/stock/reorder-level", m{"itemId": steel, "reorderPoint": "10", "reorderQty": "50"}, 403, "FORBIDDEN")
	equal(t, "reorder point", e.scalar(`SELECT reorder_point::float8::text FROM inventory.stock_balances WHERE item_id = $1 AND wbs_id IS NULL`, steel), "10")
}
