package app

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"ecms/backend/internal/platform/db"
)

const (
	projectC   = "30000000-0000-0000-0000-000000000003" // รอมอบหมาย PM ยังไม่มีงบและสัญญา
	demoVendor = "70000000-0000-0000-0000-000000000001"
)

var (
	cfo, procMgr, whsMgr, accMgr, qsMgr = user(3), user(9), user(10), user(11), user(12)
	seniorQS, procAdmin, foreman        = user(18), user(19), user(20)
)

type m = map[string]any

type document struct {
	ID, Status string
	Version    int
	CanEdit    bool
	CanSubmit  bool
	Route      *struct {
		ID, ToaCode, Status string
		Round               int
		CanDecide           bool
		Slots               []struct {
			Step                          int
			Approver, RouteReason, Status string
		}
	}
}

func (d document) approvers() string {
	var got []string
	for _, s := range d.Route.Slots {
		got = append(got, fmt.Sprintf("%d:%s", s.Step, s.Approver))
	}
	return d.Route.ToaCode + " " + strings.Join(got, " ")
}

func (d document) check(t *testing.T, status, route string) {
	t.Helper()
	if d.Status != status || d.Route == nil || d.approvers() != route {
		t.Fatalf("status %s route %+v, want %s %s", d.Status, d.Route, status, route)
	}
}

// approve ลงมติในเอกสารของ path แล้วคืนเอกสารหลังลงมติในมุมของผู้อนุมัติ
func (c *client) approve(path, decision string) document {
	c.env.t.Helper()
	var d document
	c.do("GET", path, nil, 200, &d)
	c.do("POST", "/api/v1/approvals/"+d.Route.ID+"/decision", m{"decision": decision, "comment": "ตรวจแล้ว"}, 200, nil)
	c.do("GET", path, nil, 200, &d)
	return d
}

func (c *client) submit(path string, version int) document {
	c.env.t.Helper()
	var d document
	c.do("POST", path+"/submit", m{"version": version}, 200, &d)
	return d
}

func (c *client) invalid(method, path string, body any, fields ...string) {
	c.env.t.Helper()
	var e struct{ Fields map[string]string }
	c.do(method, path, body, 422, &e)
	for _, f := range fields {
		if e.Fields[f] == "" {
			c.env.t.Errorf("%s %s: no error on %q, got %v", method, path, f, e.Fields)
		}
	}
}

func itemBody(code, name, unit string) m {
	return m{"code": code, "name": name, "spec": "", "unit": unit, "itemType": "CONSUMABLE", "referencePrice": "95.5", "qtyTolerancePct": "0"}
}

func with(body m, changes m) m {
	out := m{}
	for k, v := range body {
		out[k] = v
	}
	for k, v := range changes {
		out[k] = v
	}
	return out
}

// TC-ITM-005
func TestItemMaster(t *testing.T) {
	e := setup(t)
	padm, whs := e.login(procAdmin, false), e.login(whsMgr, true)
	var it document
	padm.do("POST", "/api/v1/items", itemBody("mat-100", "ปูนก่อฉาบสำเร็จรูป", "ถุง"), 201, &it)
	path := "/api/v1/items/" + it.ID
	padm.invalid("POST", "/api/v1/items", itemBody("MAT-100", "อย่างอื่น", "ถุง"), "code")
	it = padm.submit(path, it.Version)
	it.check(t, "PENDING_APPROVAL", "26 1:ประเสริฐ คลังทอง")
	if d := whs.approve(path, "APPROVED"); d.Status != "ACTIVE" {
		t.Fatalf("status = %s", d.Status)
	}

	padm.invalid("POST", "/api/v1/items", itemBody("MAT-101", "ปูน ก่อฉาบ  สำเร็จรูป", "ถุง"), "name")
	e.login(siteEng, false).fails("POST", "/api/v1/items", itemBody("MAT-102", "x", "ถุง"), 403, "FORBIDDEN")

	// แก้รหัสที่ใช้งานอยู่: ค่าเดิมใช้ต่อจนกว่าจะอนุมัติ และหน่วยเปลี่ยนไม่ได้
	padm.do("GET", path, nil, 200, &it)
	change := with(itemBody("MAT-100", "ปูนก่อฉาบสำเร็จรูป", "ถุง"), m{"referencePrice": "99", "isActive": true, "reason": "ราคาปรับขึ้น", "version": it.Version})
	padm.invalid("PUT", path, with(change, m{"unit": "ตัน", "reason": ""}), "unit", "reason")
	padm.do("PUT", path, change, 200, &it)
	price := func(want string) {
		t.Helper()
		var got struct{ ReferencePrice *string }
		whs.do("GET", path, nil, 200, &got)
		if got.ReferencePrice == nil || *got.ReferencePrice != want {
			t.Fatalf("price = %v, want %s", got.ReferencePrice, want)
		}
	}
	price("95.5")
	it = padm.submit(path, it.Version)
	if it.Status != "ACTIVE" || it.Route.Round != 2 {
		t.Fatalf("an approved item must stay active while a change waits, got %+v", it)
	}
	padm.fails("PUT", path, with(change, m{"version": it.Version}), 409, "CHANGED")
	whs.approve(path, "APPROVED")
	price("99")

	var site struct{ ReferencePrice *string }
	e.login(siteEng, false).do("GET", path, nil, 200, &site)
	if site.ReferencePrice != nil {
		t.Error("site engineer must not see the reference price (SRS 2.2)")
	}

	// ปิดใช้รหัส แล้วรหัสหายจากรายการเลือก
	padm.do("GET", path, nil, 200, &it)
	padm.do("PUT", path, with(change, m{"isActive": false, "reason": "เลิกใช้", "version": it.Version}), 200, &it)
	padm.submit(path, it.Version)
	if d := whs.approve(path, "APPROVED"); d.Status != "INACTIVE" {
		t.Errorf("status = %s, want INACTIVE", d.Status)
	}
	var active []struct{ ID string }
	padm.do("GET", "/api/v1/items", nil, 200, &active)
	if len(active) != 4 {
		t.Errorf("active items = %d, want 4", len(active))
	}
}

func vendorBody(tax string) m {
	return m{"name": "บจก. ทดสอบ", "taxId": tax, "branchNo": "00000", "vendorType": "SUPPLIER", "creditDays": 30,
		"bank": m{"bankCode": "KBANK", "accountName": "บจก. ทดสอบ", "accountNo": "123-4-56789-0"}}
}

type vendor struct {
	document
	BankAccounts []struct {
		Last4, Status string
		AccountNo     *string
	}
}

// TC-VND-006
func TestVendorBankChange(t *testing.T) {
	e := setup(t)
	padm, proc, fin := e.login(procAdmin, false), e.login(procMgr, true), e.login(cfo, true)
	var v vendor
	padm.do("POST", "/api/v1/vendors", vendorBody("0105551000121"), 201, &v)
	path := "/api/v1/vendors/" + v.ID
	padm.invalid("POST", "/api/v1/vendors", vendorBody("0105551000121"), "taxId")
	padm.submit(path, v.Version).check(t, "PENDING_APPROVAL", "14 1:ศิริพร ตั้งมั่น 1:อนุชา จัดหา")
	if d := proc.approve(path, "APPROVED"); d.Status != "PENDING_APPROVAL" {
		t.Fatalf("active after one approval: %s", d.Status)
	}
	if d := fin.approve(path, "APPROVED"); d.Status != "ACTIVE" {
		t.Fatalf("status = %s", d.Status)
	}

	change := func(no string) m {
		padm.do("GET", path, nil, 200, &v)
		return m{"version": v.Version, "bank": m{"bankCode": "SCB", "accountName": "บจก. ทดสอบ", "accountNo": no}}
	}
	for name, id := range map[string]string{"Senior Buyer": buyer, "MD": md, "Accounting Manager": accMgr} {
		if status, _ := e.login(id, true).send("PUT", path+"/bank-account", change("9999999999"), nil); status != 403 {
			t.Errorf("%s changed a bank account: %d (SOD-03)", name, status)
		}
	}
	padm.do("PUT", path+"/bank-account", change("2222222222"), 200, &v)
	if v.Status != "ON_HOLD_BANK" || v.Route.Round != 2 {
		t.Fatalf("got %s round %d, want ON_HOLD_BANK round 2", v.Status, v.Route.Round)
	}
	e.login(md, true).fails("POST", "/api/v1/approvals/"+v.Route.ID+"/decision", m{"decision": "APPROVED"}, 403, "NOT_YOUR_TURN")

	// ผู้อนุมัติที่ถึงคิวเห็นเลขเต็มเพื่อตรวจ คนอื่นเห็น 4 ตัวท้าย
	var seen vendor
	fin.do("GET", path, nil, 200, &seen)
	if n := seen.BankAccounts[0].AccountNo; n == nil || *n != "2222222222" {
		t.Errorf("approver sees %v", n)
	}
	if n := seen.BankAccounts[1].AccountNo; n != nil {
		t.Errorf("approver sees the old account %v", *n)
	}
	e.login(accMgr, true).do("GET", path, nil, 200, &seen)
	if seen.BankAccounts[0].AccountNo != nil || seen.BankAccounts[0].Last4 != "2222" {
		t.Errorf("accounting sees %+v", seen.BankAccounts[0])
	}

	// ส่งกลับ: ยังพักการจ่ายเงิน แก้แล้วส่งใหม่ได้ ไม่อนุมัติ: กลับไปใช้บัญชีเดิม
	if d := fin.approve(path, "RETURNED"); d.Status != "ON_HOLD_BANK" {
		t.Errorf("after return = %s", d.Status)
	}
	padm.do("PUT", path+"/bank-account", change("3333333333"), 200, &v)
	if d := proc.approve(path, "REJECTED"); d.Status != "ACTIVE" {
		t.Errorf("after reject = %s", d.Status)
	}
	padm.do("PUT", path+"/bank-account", change("4444444444"), 200, &v)
	proc.approve(path, "APPROVED")
	fin.approve(path, "APPROVED")
	var last4 string
	must(t, e.owner.QueryRow(`SELECT account_no_last4 FROM procurement.vendor_bank_accounts WHERE vendor_id = $1 AND status = 'ACTIVE'`, v.ID).Scan(&last4))
	if last4 != "4444" {
		t.Errorf("active account = %s", last4)
	}
	var plain int
	must(t, e.owner.QueryRow(`SELECT count(*) FROM procurement.vendor_bank_accounts WHERE position('4444444444'::bytea IN account_no_enc) > 0`).Scan(&plain))
	if plain != 0 {
		t.Error("account number is stored in plain text")
	}
}

func TestVendorRequestAndBankToken(t *testing.T) {
	e := setup(t)
	buy, padm := e.login(buyer, false), e.login(procAdmin, false)
	buy.fails("POST", "/api/v1/vendors", vendorBody("0105551000130"), 403, "SOD_03")
	request := with(vendorBody("0105551000130"), nil)
	delete(request, "bank")
	var v vendor
	buy.do("POST", "/api/v1/vendors", request, 201, &v)
	if v.Status != "REQUESTED" || v.CanEdit {
		t.Fatalf("got %+v", v.document)
	}
	buy.fails("GET", "/api/v1/vendors/"+demoVendor, nil, 404, "NOT_FOUND")
	var mine []struct{ ID string }
	buy.do("GET", "/api/v1/vendors", nil, 200, &mine)
	if len(mine) != 1 {
		t.Errorf("buyer sees %d vendors, want own request only", len(mine))
	}

	path := "/api/v1/vendors/" + v.ID
	padm.do("PUT", path, with(request, m{"version": v.Version}), 200, &v)
	padm.invalid("POST", path+"/submit", m{"version": v.Version}, "bank.accountNo")
	padm.do("PUT", path, with(vendorBody("0105551000130"), m{"version": v.Version}), 200, &v)

	// SOD-09: ผู้ถือ token ธนาคารถูกข้าม และ MD เข้าแทนไม่ได้ จึงไม่มีผู้อนุมัติ
	exec(t, e, `UPDATE iam.users SET holds_bank_token = true WHERE id = $1`, cfo)
	padm.fails("POST", path+"/submit", m{"version": v.Version}, 422, "NO_APPROVER")
	exec(t, e, `UPDATE iam.users SET holds_bank_token = false WHERE id = $1`, cfo)
	d := padm.submit(path, v.Version)
	exec(t, e, `UPDATE iam.users SET holds_bank_token = true WHERE id = $1`, cfo)
	e.login(cfo, true).fails("POST", "/api/v1/approvals/"+d.Route.ID+"/decision", m{"decision": "APPROVED"}, 403, "SOD_09")
}

func contractBody(project string) m {
	return m{"projectId": project, "contractNo": "CT-1", "clientTaxId": "0105551000999", "originalValue": "38000000", "advancePct": "10", "retentionPct": "5",
		"deliveryDate": "2027-12-31",
		"milestones":   []m{{"description": "งวด 1", "pct": "33.3333", "dueDate": "2027-03-31"}, {"description": "งวด 2", "pct": "66.6667", "dueDate": nil}},
		"guarantees":   []m{{"kind": "PERFORMANCE", "bankName": "ธนาคาร", "referenceNo": "LG-1", "amount": "1900000", "expiresOn": "2028-01-31"}}}
}

// TC-CNT-002
func TestClientContract(t *testing.T) {
	e := setup(t)
	pmo, acc := e.login(seniorPM, true), e.login(accMgr, true)
	pmo.invalid("POST", "/api/v1/contracts", with(contractBody(projectC), m{"milestones": []m{{"description": "งวด 1", "pct": "99"}}}), "milestones")
	var c document
	pmo.do("POST", "/api/v1/contracts", contractBody(projectC), 201, &c)
	path := "/api/v1/contracts/" + c.ID
	pmo.invalid("POST", "/api/v1/contracts", with(contractBody(projectC), m{"contractNo": "CT-2"}), "projectId")

	// PMO A เป็นผู้สร้าง ช่อง Senior PM จึงไปหาผู้อนุมัติทดแทน
	c = pmo.submit(path, c.Version)
	c.check(t, "PENDING_APPROVAL", "22 1:วรรณา บัญชา 1:นภา สุขเกษม")
	pmo.fails("POST", "/api/v1/approvals/"+c.Route.ID+"/decision", m{"decision": "APPROVED"}, 403, "NOT_YOUR_TURN")

	// ไม่อนุมัติแล้วแก้ส่งใหม่ได้
	acc.approve(path, "REJECTED")
	pmo.do("GET", path, nil, 200, &c)
	pmo.do("PUT", path, with(contractBody(projectC), m{"originalValue": "39000000", "version": c.Version}), 200, &c)
	pmo.submit(path, c.Version)
	acc.approve(path, "APPROVED")
	if d := e.login(seniorPM2, true).approve(path, "APPROVED"); d.Status != "APPROVED_LOCKED" {
		t.Fatalf("status = %s", d.Status)
	}
	pmo.do("GET", path, nil, 200, &c)
	pmo.fails("PUT", path, with(contractBody(projectC), m{"originalValue": "1", "version": c.Version}), 409, "CONTRACT_LOCKED")
	if _, err := e.owner.Exec(`UPDATE project.payment_milestones SET pct = 1 WHERE contract_id = $1`, c.ID); !db.Violates(err, "contract_locked") {
		t.Errorf("database let a locked milestone change: %v", err)
	}
	e.login(pmB, false).fails("GET", path, nil, 404, "NOT_FOUND")
	e.login(buyer, false).fails("GET", path, nil, 403, "FORBIDDEN")
}

func TestProjectAssignmentAndTeam(t *testing.T) {
	e := setup(t)
	pmo := e.login(seniorPM, true)
	var p struct {
		ID, Status string
		Version    int
	}
	body := m{"code": "P-2604", "name": "อาคารจอดรถ", "clientName": "ลูกค้า", "startDate": "2027-01-01", "endDate": "2027-12-31", "seniorPmId": seniorPM}
	pmo.invalid("POST", "/api/v1/projects", with(body, m{"endDate": "2026-12-31", "seniorPmId": pm}), "endDate")
	pmo.invalid("POST", "/api/v1/projects", with(body, m{"seniorPmId": pm}), "seniorPmId")
	pmo.do("POST", "/api/v1/projects", body, 201, &p)
	path := "/api/v1/projects/" + p.ID
	manager := e.login(pmB, false)
	manager.fails("GET", path, nil, 404, "NOT_FOUND")
	manager.fails("PUT", path+"/pm", m{"pmId": pmB, "version": p.Version}, 403, "FORBIDDEN")

	pmo.invalid("PUT", path+"/pm", m{"pmId": siteEng, "version": p.Version}, "pmId")
	exec(t, e, `UPDATE iam.users SET status = 'TERMINATED' WHERE id = $1`, pm)
	pmo.invalid("PUT", path+"/pm", m{"pmId": pm, "version": p.Version}, "pmId")
	exec(t, e, `UPDATE iam.users SET status = 'ACTIVE' WHERE id = $1`, pm)
	pmo.do("PUT", path+"/pm", m{"pmId": pmB, "version": p.Version}, 200, &p)
	if p.Status != "ACTIVE" {
		t.Errorf("status = %s", p.Status)
	}
	manager.do("GET", path, nil, 200, nil) // เห็นทันทีโดยไม่ต้องล็อกอินใหม่

	var leads struct {
		PMs []struct {
			ID, RemainingValue             string
			ProjectCount, UnvaluedProjects int
		}
	}
	pmo.do("GET", "/api/v1/project-leads", nil, 200, &leads)
	for _, l := range leads.PMs {
		if l.ID == pmB && (l.ProjectCount != 2 || l.RemainingValue != "3500000" || l.UnvaluedProjects != 1) {
			t.Errorf("workload = %+v", l)
		}
	}

	add := m{"userId": foreman, "roleCode": "FOREMAN"}
	e.login(pm, false).fails("POST", path+"/team", add, 403, "FORBIDDEN")
	pmo.fails("POST", path+"/team", add, 403, "FORBIDDEN")
	manager.invalid("POST", path+"/team", m{"userId": foreman, "roleCode": "QC_ENGINEER"}, "userId")
	manager.invalid("POST", path+"/team", m{"userId": pm, "roleCode": "PM"}, "roleCode")
	manager.do("POST", path+"/team", add, 200, nil)
	worker := e.login(foreman, false)
	worker.do("GET", path, nil, 200, nil)
	manager.do("DELETE", path+"/team/"+foreman+"/FOREMAN", nil, 200, nil)
	worker.fails("GET", path, nil, 404, "NOT_FOUND")
}

func TestReassignedPMTakesOverPendingApprovals(t *testing.T) {
	e := setup(t)
	p := e.login(siteEng, false).submitPR(tiles, 10)
	var project struct{ Version int }
	pmo := e.login(seniorPM, true)
	pmo.do("GET", "/api/v1/projects/"+projectA, nil, 200, &project)
	pmo.do("PUT", "/api/v1/projects/"+projectA+"/pm", m{"pmId": pmB, "version": project.Version}, 200, nil)
	e.login(pm, false).fails("POST", "/api/v1/approvals/"+p.Route.ID+"/decision", m{"decision": "APPROVED"}, 403, "NOT_YOUR_TURN")
	if s := e.login(pmB, false).decide(p, "APPROVED", ""); s != "APPROVED" {
		t.Errorf("status = %s", s)
	}
}

func boqBody(lines ...m) m { return m{"projectId": projectC, "overPriceReason": "", "lines": lines} }

func boqLine(wbs, item, unit, qty, selling, control string) m {
	return m{"wbsCode": wbs, "itemCode": item, "description": "งาน", "unit": unit, "qty": qty, "sellingAmount": selling, "controlAmount": control}
}

// TC-BOQ-001
func TestMasterBOQ(t *testing.T) {
	e := setup(t)
	qs := e.login(seniorQS, false)
	steelLine := boqLine("05-100", "STL-012", "เส้น", "1000", "230000", "190000")
	qs.invalid("POST", "/api/v1/boqs", boqBody(boqLine("99-999", "STL-012", "ตัน", "0", "1", "1.005")), "lines.0.wbsCode", "lines.0.unit", "lines.0.qty", "lines.0.controlAmount")
	qs.invalid("POST", "/api/v1/boqs", with(boqBody(steelLine), m{"projectId": projectA}), "projectId")
	var q document
	qs.do("POST", "/api/v1/boqs", boqBody(steelLine, boqLine("05-100", "", "งาน", "1", "100", "150.50"), boqLine("03-100", "", "ลบ.ม.", "10", "50000", "40000")), 201, &q)
	path := "/api/v1/boqs/" + q.ID
	qs.invalid("POST", "/api/v1/boqs", boqBody(steelLine), "projectId")

	qs.invalid("POST", path+"/submit", m{"version": q.Version}, "lines.1.controlAmount")
	qs.do("PUT", path, m{"projectId": projectC, "overPriceReason": "งานแถมลูกค้า", "version": q.Version,
		"lines": []m{steelLine, boqLine("05-100", "", "งาน", "1", "100", "150.50"), boqLine("03-100", "", "ลบ.ม.", "10", "50000", "40000")}}, 200, &q)
	q = qs.submit(path, q.Version)
	q.check(t, "PENDING_APPROVAL", "13 1:ปรีชา คำนวณ 2:ธีรพงศ์ วัฒนกิจ")
	if _, err := e.owner.Exec(`UPDATE cost.boq_lines SET control_amount = 1 WHERE boq_id = $1`, q.ID); !db.Violates(err, "boq_locked") {
		t.Errorf("database let a pending BOQ change: %v", err)
	}
	e.login(qsMgr, true).approve(path, "APPROVED")
	if d := e.login(md, true).approve(path, "APPROVED"); d.Status != "APPROVED_LOCKED" {
		t.Fatalf("status = %s", d.Status)
	}

	var budgets []struct{ WBSCode, Control string }
	qs.do("GET", "/api/v1/projects/"+projectC+"/budgets", nil, 200, &budgets)
	if got := fmt.Sprint(budgets); got != "[{03-100 40000} {05-100 190150.5}]" {
		t.Errorf("budgets = %s", got)
	}
	var ledger string
	must(t, e.owner.QueryRow(`SELECT sum(delta_control)::text FROM cost.budget_ledger WHERE source_id = $1`, q.ID).Scan(&ledger))
	if ledger != "230150.50" {
		t.Errorf("ledger = %s", ledger)
	}

	qs.fails("PUT", path, with(boqBody(steelLine), m{"version": 99}), 409, "BOQ_LOCKED")
	if _, err := e.owner.Exec(`UPDATE cost.boq_lines SET control_amount = 1 WHERE boq_id = $1`, q.ID); !db.Violates(err, "boq_locked") {
		t.Errorf("database let a locked BOQ change: %v", err)
	}
	qs.invalid("POST", "/api/v1/boqs", boqBody(steelLine), "projectId")
	e.login(siteEng, false).fails("GET", path, nil, 403, "FORBIDDEN")
}

func TestRejectedBOQGetsNewRevision(t *testing.T) {
	e := setup(t)
	qs := e.login(seniorQS, false)
	line := boqLine("03-100", "", "งาน", "1", "10", "5")
	var q struct {
		document
		DocNo string
	}
	qs.do("POST", "/api/v1/boqs", boqBody(line), 201, &q)
	qs.submit("/api/v1/boqs/"+q.ID, q.Version)
	e.login(qsMgr, true).approve("/api/v1/boqs/"+q.ID, "REJECTED")
	qs.do("POST", "/api/v1/boqs", boqBody(line), 201, &q)
	if q.DocNo != "BOQ-P-2603-R2" {
		t.Errorf("doc no = %s", q.DocNo)
	}
}

func TestBOQQuantityLeftForSite(t *testing.T) {
	e := setup(t)
	eng := e.login(siteEng, false)
	eng.submitPR(rebar, 25)
	status, body := eng.send("GET", "/api/v1/projects/"+projectA+"/boq-items", nil, nil)
	if status != 200 || !strings.Contains(string(body), `"boqQty":"10000","requestedQty":"25","remainingQty":"9975"`) || strings.Contains(string(body), "mount") {
		t.Errorf("%d %s", status, body)
	}
}

type parsed struct {
	Lines  []struct{ WBSCode, ItemCode, Qty, SellingAmount, ControlAmount string }
	Errors []struct {
		Row     int
		Message string
	}
}

func (c *client) parse(file []byte, want int) parsed {
	c.env.t.Helper()
	res, err := c.http.Post(c.env.url+"/api/v1/boqs/parse", "application/octet-stream", bytes.NewReader(file))
	must(c.env.t, err)
	defer res.Body.Close()
	var buf bytes.Buffer
	_, err = buf.ReadFrom(res.Body)
	must(c.env.t, err)
	if res.StatusCode != want {
		c.env.t.Fatalf("parse = %d %s, want %d", res.StatusCode, buf.String(), want)
	}
	var p parsed
	if want == http.StatusOK {
		must(c.env.t, json.Unmarshal(buf.Bytes(), &p))
	}
	return p
}

func TestBOQFile(t *testing.T) {
	e := setup(t)
	qs := e.login(seniorQS, false)

	// เปิดไฟล์แม่แบบ กรอก แล้วนำเข้ากลับ
	_, template := qs.send("GET", "/api/v1/boqs/template", nil, nil)
	f, err := excelize.OpenReader(bytes.NewReader(template))
	must(t, err)
	must(t, f.SetSheetRow("BOQ", "A2", &[]any{"05-100", "STL-012", "เหล็ก", "เส้น", 100.5, 0.1 + 0.2, 25000}))
	must(t, f.SetSheetRow("BOQ", "A4", &[]any{"03-100", "", "คอนกรีต", "ลบ.ม.", 10, 50000, 40000}))
	var buf bytes.Buffer
	must(t, f.Write(&buf))
	p := qs.parse(buf.Bytes(), 200)
	if len(p.Errors) != 0 || len(p.Lines) != 2 || p.Lines[0].SellingAmount != "0.3" || p.Lines[0].Qty != "100.5" {
		t.Fatalf("got %+v", p)
	}

	// บรรทัดผิดปฏิเสธทั้งไฟล์ และเลขแถวตรงกับไฟล์
	buf.Reset()
	w := csv.NewWriter(&buf)
	must(t, w.WriteAll([][]string{{"โครงการ ทดสอบ"}, {"รหัส WBS", "รายการ", "หน่วย", "ปริมาณ", "ราคาเสนอขาย", "Control Budget"},
		{"03-100", "ดี", "งาน", "1", "1,000.00", "900"}, {"77-777", "ไม่มี WBS", "งาน", "x", "1", "1"}}))
	p = qs.parse(buf.Bytes(), 200)
	if len(p.Lines) != 0 || len(p.Errors) != 2 || p.Errors[0].Row != 4 {
		t.Errorf("got %+v", p)
	}
	qs.parse([]byte("a,b\n1,2\n"), 422)
	qs.parse([]byte("PK\x03\x04broken"), 422)
}

func TestWBSCodes(t *testing.T) {
	e := setup(t)
	cost := e.login(costMgr, true)
	var w struct{ ID string }
	cost.do("POST", "/api/v1/wbs-codes", m{"code": "10-100", "name": "งานสี", "isActive": true}, 201, &w)
	cost.invalid("POST", "/api/v1/wbs-codes", m{"code": "10-100", "name": "ซ้ำ", "isActive": true}, "code")
	cost.do("PUT", "/api/v1/wbs-codes/"+w.ID, m{"code": "10-100", "name": "งานสี", "isActive": false}, 200, nil)
	e.login(seniorQS, false).invalid("POST", "/api/v1/boqs", boqBody(boqLine("10-100", "", "งาน", "1", "2", "1")), "lines.0.wbsCode")
	e.login(pm, false).fails("POST", "/api/v1/wbs-codes", m{"code": "1", "name": "x", "isActive": true}, 403, "FORBIDDEN")
}
