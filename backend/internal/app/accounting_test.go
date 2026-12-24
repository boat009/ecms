package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/project"
)

var siteAdmin, costEng, coMD, auditor = user(23), user(26), user(2), user(16)

const (
	invoices = "/api/v1/ap-invoices/"
	payments = "/api/v1/ap-payments/"
	billings = "/api/v1/ar-billings/"
	vouchers = "/api/v1/petty-cash/vouchers/"
	eacs     = "/api/v1/eac-reviews/"
	openings = "/api/v1/opening-balances/"
	bt       = "/api/v1/budget-transfers/"
)

func post(c *client, path string, body m, want int) (d document) {
	c.env.t.Helper()
	c.do("POST", strings.TrimSuffix(path, "/"), body, want, &d)
	return d
}

func (c *client) get(path string) (d document) {
	c.env.t.Helper()
	c.do("GET", path, nil, 200, &d)
	return d
}

func (c *client) raw(method, path string, body []byte, want int) []byte {
	c.env.t.Helper()
	req, err := http.NewRequest(method, c.env.url+path, bytes.NewReader(body))
	must(c.env.t, err)
	res, err := c.http.Do(req)
	must(c.env.t, err)
	defer res.Body.Close()
	var out bytes.Buffer
	_, err = out.ReadFrom(res.Body)
	must(c.env.t, err)
	if res.StatusCode != want {
		c.env.t.Fatalf("%s %s = %d %s, want %d", method, path, res.StatusCode, out.Bytes(), want)
	}
	return out.Bytes()
}

// ---- เจ้าหนี้และจ่ายเงิน

// payee เปิดคู่ค้าที่มีบัญชีธนาคารผ่านการอนุมัติ
func (e *env) payee(tax string) string {
	e.t.Helper()
	c := e.login(procAdmin, false)
	v := post(c, "/api/v1/vendors", vendorBody(tax), 201)
	c.submit("/api/v1/vendors/"+v.ID, v.Version)
	e.approveAll("/api/v1/vendors/" + v.ID)
	return v.ID
}

// received สั่งซื้อราคาเส้นละ 200 บาทและรับครบ
func (e *env) received(vendor string, qty int) (order, string) {
	e.t.Helper()
	prID, line := e.approvedPR(siteEng, tiles, qty)
	o := e.approvedPO(with(poBody(prID, line, qty, "200"), m{"vendorId": vendor}))
	var g receipt
	e.login(siteStore, false).do("POST", "/api/v1/goods-receipts", receiptBody(o, fmt.Sprint(qty), nil), 201, &g)
	return o, g.ID
}

func invoiceBody(o order, gr, no, qty, amount, vat string) m {
	return m{"poId": o.ID, "invoiceNo": no, "documentDate": db.Today(), "dueDate": later, "receiptIds": []string{gr}, "vat": vat, "wht": "0",
		"lines": []m{{"poLineId": o.Lines[0].ID, "qty": qty, "amount": amount}}}
}

func payBody(vendor string, lines ...string) m {
	var list []m
	for i := 0; i < len(lines); i += 2 {
		list = append(list, m{"invoiceId": lines[i], "amount": lines[i+1]})
	}
	return m{"vendorId": vendor, "payOn": db.Today(), "note": "", "lines": list}
}

// TC-AP-019, SOD-07 และ TOA #20
func TestThreeWayMatch(t *testing.T) {
	e := setup(t)
	acc := e.login(accountant, false)
	vendor := e.payee("0105551000121")
	o, gr := e.received(vendor, 250) // 50,000 บาท

	e.login(auditor, false).fails("POST", "/api/v1/ap-invoices", invoiceBody(o, gr, "INV-1", "250", "50000.40", "3500.03"), 403, "FORBIDDEN")
	exec(t, e, `UPDATE procurement.goods_receipts SET received_by = $2 WHERE id = $1`, gr, accountant)
	acc.fails("POST", "/api/v1/ap-invoices", invoiceBody(o, gr, "INV-1", "250", "50000.40", "3500.03"), 403, "SOD_07")
	exec(t, e, `UPDATE procurement.goods_receipts SET received_by = $2 WHERE id = $1`, gr, siteStore)

	pass := post(acc, invoices, invoiceBody(o, gr, "INV-1", "250", "50000.40", "3500.03"), 201)
	equal(t, "0.40 baht over", pass.Status, "MATCHED")
	acc.invalid("POST", "/api/v1/ap-invoices", invoiceBody(o, gr, "INV-2", "250", "50000", "3500"), "receiptIds")
	acc.do("POST", invoices+pass.ID+"/cancel", m{"reason": "เลขที่ผิด", "version": pass.Version}, 200, nil)

	cases := []struct{ name, qty, amount, vat, want string }{
		{"100 บาทพอดี", "250", "50100", "3507", "MATCHED"},
		{"เกิน 150 บาท", "250", "50150", "3510.50", "ON_HOLD_MATCH"},
		{"จำนวนเกินที่รับ", "251", "50200", "3514", "ON_HOLD_MATCH"},
		{"VAT ไม่ตรงอัตรา", "250", "50000", "4000", "ON_HOLD_MATCH"},
	}
	var held document
	for i, c := range cases {
		held = post(acc, invoices, invoiceBody(o, gr, fmt.Sprintf("INV-C%d", i), c.qty, c.amount, c.vat), 201)
		equal(t, c.name, held.Status, c.want)
		if i < len(cases)-1 {
			acc.do("POST", invoices+held.ID+"/cancel", m{"reason": "ทดสอบ", "version": held.Version}, 200, nil)
		}
	}
	acc.invalid("POST", "/api/v1/ap-payments", payBody(vendor, held.ID, "100"), "lines.0.amount")
	acc.do("POST", invoices+held.ID+"/unlock", m{"reason": "ผู้ขายคิด VAT ปัดเศษ", "version": held.Version}, 200, &held)
	held.check(t, "ON_HOLD_MATCH", "20 1:วรรณา บัญชา")
	mgr := e.login(accMgr, true)
	mgr.fails("POST", "/api/v1/approvals/"+held.Route.ID+"/decision", m{"decision": "APPROVED", "comment": ""}, 422, "INVALID_INPUT")
	equal(t, "unlocked", mgr.approve(invoices+held.ID, "APPROVED").Status, "UNLOCKED")

	o2, gr2 := e.received(vendor, 10)
	acc.invalid("POST", "/api/v1/ap-invoices", invoiceBody(o2, gr2, "INV-C3", "10", "2000", "140"), "invoiceNo")
	acc.invalid("POST", "/api/v1/ap-invoices", invoiceBody(o, gr2, "INV-X", "10", "2000", "140"), "receiptIds")
	var orders []struct{ ID string }
	acc.do("GET", invoices+"matchable-orders", nil, 200, &orders)
	equal(t, "orders waiting", len(orders), 1)
	equal(t, "order waiting", orders[0].ID, o2.ID)
}

// TOA #11, SOD-03 และ SOD-06
func TestPayment(t *testing.T) {
	e := setup(t)
	acc := e.login(accountant, false)
	vendor := e.payee("0105551000121")
	o, gr := e.received(vendor, 1000) // 200,000 + VAT 14,000
	inv := post(acc, invoices, invoiceBody(o, gr, "INV-1", "1000", "200000", "14000"), 201)

	acc.invalid("POST", "/api/v1/ap-payments", payBody(vendor, inv.ID, "214000.01"), "lines.0.amount")
	acc.invalid("POST", "/api/v1/ap-payments", payBody(e.payee("0105551000130"), inv.ID, "1"), "lines.0.amount")
	acc.fails("POST", "/api/v1/ap-payments", payBody(vendorB, inv.ID, "1"), 422, "VENDOR_ON_HOLD")

	small := post(acc, payments, payBody(vendor, inv.ID, "10000"), 201)
	acc.invalid("POST", "/api/v1/ap-payments", payBody(vendor, inv.ID, "204000.01"), "lines.0.amount")
	big := post(acc, payments, payBody(vendor, inv.ID, "204000"), 201)
	acc.submit(payments+small.ID, small.Version).check(t, "PENDING_APPROVAL", "11A 1:วรรณา บัญชา")
	acc.submit(payments+big.ID, big.Version).check(t, "PENDING_APPROVAL", "11B 1:วรรณา บัญชา 1:ธีรพงศ์ วัฒนกิจ")
	acc.fails("POST", "/api/v1/approvals/"+acc.get(payments+small.ID).Route.ID+"/decision", m{"decision": "APPROVED"}, 403, "NOT_YOUR_TURN")
	equal(t, "approved", e.login(accMgr, true).approve(payments+small.ID, "APPROVED").Status, "APPROVED")

	// บัญชีธนาคารถูกขอเปลี่ยนระหว่างรอ ต้องอนุมัติจ่ายไม่ได้
	padm := e.login(procAdmin, false)
	e.login(accMgr, true).approve(payments+big.ID, "APPROVED")
	v := padm.get("/api/v1/vendors/" + vendor)
	padm.do("PUT", "/api/v1/vendors/"+vendor+"/bank-account", m{"version": v.Version, "bank": m{"bankCode": "SCB", "accountName": "บจก. ทดสอบ", "accountNo": "2222222222"}}, 200, nil)
	boss := e.login(md, true)
	route := boss.get(payments + big.ID).Route.ID
	boss.fails("POST", "/api/v1/approvals/"+route+"/decision", m{"decision": "APPROVED"}, 422, "VENDOR_ON_HOLD")
	e.approveAll("/api/v1/vendors/" + vendor)
	boss.fails("POST", "/api/v1/approvals/"+route+"/decision", m{"decision": "APPROVED"}, 422, "BANK_CHANGED")
	equal(t, "returned", boss.approve(payments+big.ID, "RETURNED").Status, "RETURNED")

	// ผู้ที่แตะบัญชีธนาคารของคู่ค้า ห้ามอนุมัติและห้ามทำใบจ่าย
	exec(t, e, `UPDATE procurement.vendor_bank_accounts SET changed_by = $2 WHERE vendor_id = $1 AND status = 'ACTIVE'`, vendor, accMgr)
	big = acc.get(payments + big.ID)
	acc.do("PUT", payments+big.ID, with(payBody(vendor, inv.ID, "150000"), m{"version": big.Version}), 200, &big)
	// CFO อนุมัติบัญชีธนาคารไว้ จึงข้ามจากผู้จัดการบัญชีไปถึง MD
	acc.submit(payments+big.ID, big.Version).check(t, "PENDING_APPROVAL", "11A 1:ธีรพงศ์ วัฒนกิจ")
	exec(t, e, `UPDATE procurement.vendor_bank_accounts SET changed_by = $2 WHERE vendor_id = $1 AND status = 'ACTIVE'`, vendor, accountant)
	acc.fails("POST", "/api/v1/ap-payments", payBody(vendor, inv.ID, "1"), 403, "SOD_03")

	var got struct{ Approved, InPayment, Open string }
	acc.do("GET", invoices+inv.ID, nil, 200, &got)
	equal(t, "invoice", got.Approved+"/"+got.InPayment+"/"+got.Open, "10000/150000/54000")
	// PM ของโครงการอื่นไม่เห็นใบจ่ายของโครงการ A
	e.login(pmB, false).fails("GET", payments+small.ID, nil, 404, "NOT_FOUND")
	e.login(pm, false).do("GET", payments+small.ID, nil, 200, nil)
}

// ---- ลูกหนี้

const contractB = "60000000-0000-0000-0000-000000000001"

func billBody(kind, gross string, changes m) m {
	return with(m{"contractId": contractB, "kind": kind, "milestoneId": nil, "description": "งวดงาน", "gross": gross, "vatRate": "7", "clientReference": "IPC-1",
		"documentDate": db.Today(), "dueDate": later}, changes)
}

func (e *env) billed(body m) string {
	e.t.Helper()
	acc := e.login(accountant, false)
	b := post(acc, billings, body, 201)
	acc.submit(billings+b.ID, b.Version)
	e.approveAll(billings + b.ID)
	equal(e.t, "billing", acc.get(billings+b.ID).Status, "APPROVED")
	return b.ID
}

type billing struct {
	document
	AdvanceDeduct, RetentionDeduct, VAT, Receivable, Outstanding string
	Receipts                                                     []struct{ ID string }
}

// TC-AR-022: สัญญา 3,500,000 ล่วงหน้า 10% ประกัน 5%
func TestClientBilling(t *testing.T) {
	e := setup(t)
	acc := e.login(accountant, false)
	adv := post(acc, billings, billBody("ADVANCE", "350000.01", nil), 201)
	acc.fails("POST", billings+adv.ID+"/submit", m{"version": adv.Version}, 422, "OVER_CONTRACT")
	acc.do("PUT", billings+adv.ID, with(billBody("ADVANCE", "350000", nil), m{"version": adv.Version}), 200, &adv)
	acc.submit(billings+adv.ID, adv.Version).check(t, "PENDING_APPROVAL", "18 1:มาลี ภูผา 2:วรรณา บัญชา")
	e.approveAll(billings + adv.ID)

	var b billing
	acc.do("POST", "/api/v1/ar-billings", billBody("PROGRESS", "1050000", m{"clientReference": ""}), 201, &b)
	equal(t, "amounts", strings.Join([]string{b.AdvanceDeduct, b.RetentionDeduct, b.VAT, b.Receivable}, "/"), "105000/52500/66150/958650")
	acc.invalid("POST", billings+b.ID+"/submit", m{"version": b.Version}, "clientReference")
	acc.do("PUT", billings+b.ID, with(billBody("PROGRESS", "1050000", nil), m{"version": b.Version}), 200, &b)
	acc.submit(billings+b.ID, b.Version)
	acc.fails("POST", billings+b.ID+"/receipts", m{"receivedOn": db.Today(), "amount": "1", "wht": "0", "reference": ""}, 409, "CHANGED")
	e.approveAll(billings + b.ID)

	over := post(acc, billings, billBody("PROGRESS", "2450000.01", nil), 201)
	acc.fails("POST", billings+over.ID+"/submit", m{"version": over.Version}, 422, "OVER_CONTRACT")
	ret := post(acc, billings, billBody("RETENTION", "52500.01", nil), 201)
	acc.fails("POST", billings+ret.ID+"/submit", m{"version": ret.Version}, 422, "OVER_CONTRACT")
	// งวดสุดท้ายหักเงินล่วงหน้าที่เหลือทั้งหมด
	var last billing
	acc.do("PUT", billings+over.ID, with(billBody("PROGRESS", "2450000", nil), m{"version": over.Version}), 200, &last)
	equal(t, "advance left", last.AdvanceDeduct, "245000")

	pay := func(amount, wht string) m {
		return m{"receivedOn": db.Today(), "amount": amount, "wht": wht, "reference": "KBANK"}
	}
	acc.invalid("POST", billings+b.ID+"/receipts", pay("958650", "0.01"), "amount")
	acc.do("POST", billings+b.ID+"/receipts", pay("500000", "0"), 201, &b)
	equal(t, "part paid", b.Status+" "+b.Outstanding, "PARTIALLY_PAID 458650")
	acc.do("POST", billings+b.ID+"/receipts", pay("430300", "28350"), 201, &b)
	equal(t, "paid", b.Status+" "+b.Outstanding, "PAID 0")
	acc.do("POST", billings+b.ID+"/receipts/"+b.Receipts[1].ID+"/void", m{"reason": "ผิดบัญชี", "version": b.Version}, 200, &b)
	equal(t, "void", b.Status+" "+b.Outstanding, "PARTIALLY_PAID 458650")

	exec(t, e, `UPDATE finance.ar_billings SET document_date = $2::date - 90, posting_date = $2::date - 90, due_date = $2::date - 45 WHERE id = $1`, b.ID, db.Today())
	var aging struct {
		Buckets []struct{ Bucket, Exposure, Provision string }
	}
	acc.do("GET", "/api/v1/ar-aging", nil, 200, &aging)
	equal(t, "31-60 days", fmt.Sprint(aging.Buckets[2]), "{D31_60 458650 22932.5}")
	equal(t, "current", aging.Buckets[0].Exposure, "374500") // เงินล่วงหน้ารวม VAT
	e.login(pm, false).fails("GET", billings+b.ID, nil, 404, "NOT_FOUND")
}

// ---- เงินสดย่อย

func voucherBody(amount string, changes m) m {
	return with(m{"kind": "EXPENSE", "projectId": projectA, "wbsId": tiles, "payee": "ร้านวัสดุ สมมติ", "category": "MATERIAL", "amount": amount, "documentDate": db.Today(), "note": ""}, changes)
}

func (c *client) spend(body m) document {
	c.env.t.Helper()
	v := post(c, vouchers, body, 201)
	c.raw("PUT", vouchers+v.ID+"/photos/"+uuid.NewString(), jpeg, 204)
	return c.submit(vouchers+v.ID, v.Version)
}

// TC-PC-025
func TestPettyCash(t *testing.T) {
	e := setup(t)
	site, mgr, acc := e.login(siteAdmin, false), e.login(accMgr, true), e.login(accountant, false)
	fund := "/api/v1/projects/" + projectA + "/petty-cash-fund"
	site.invalid("POST", "/api/v1/petty-cash/vouchers", voucherBody("100", nil), "projectId")
	e.login(pm, false).fails("PUT", fund, m{"custodianId": siteAdmin, "limit": "20000", "version": 0}, 403, "FORBIDDEN")
	mgr.invalid("PUT", fund, m{"custodianId": siteEng, "limit": "20000", "version": 0}, "custodianId")
	mgr.do("PUT", fund, m{"custodianId": siteAdmin, "limit": "20000", "version": 0}, 204, nil)

	acc.fails("POST", "/api/v1/petty-cash/vouchers", voucherBody("100", nil), 403, "FORBIDDEN")
	spent := e.spent(projectA, tiles)
	first := post(site, vouchers, voucherBody("2500", m{"payee": "ปั๊มน้ำมัน สมมติ"}), 201)
	site.invalid("POST", vouchers+first.ID+"/submit", m{"version": first.Version}, "photos")
	site.raw("PUT", vouchers+first.ID+"/photos/"+uuid.NewString(), []byte("%PDF-1.4"), 422)
	photo := vouchers + first.ID + "/photos/" + uuid.NewString()
	site.raw("PUT", photo, jpeg, 204)
	site.raw("PUT", photo, jpeg, 204) // ส่งซ้ำได้
	equal(t, "photo", len(acc.raw("GET", photo, nil, 200)), len(jpeg))
	site.submit(vouchers+first.ID, first.Version).check(t, "PENDING_APPROVAL", "23A 1:กิตติ ชัยวงศ์")
	site.raw("DELETE", photo, nil, 409)
	e.approveAll(vouchers + first.ID)
	equal(t, "actual", spent(), "0/0/2500")

	// ซอยบิลร้านเดียวกัน 3,500 สองใบ เว้นวรรคต่างกันก็นับรวม
	a := site.spend(voucherBody("3500", nil))
	a.check(t, "PENDING_APPROVAL", "23A 1:กิตติ ชัยวงศ์")
	b := site.spend(voucherBody("3500", m{"payee": "ร้านวัสดุสมมติ"}))
	b.check(t, "PENDING_APPROVAL", "23B 1:กิตติ ชัยวงศ์ 2:วิชัย เรืองเดช")
	equal(t, "exceptions", e.scalar(`SELECT count(*) FROM core.control_exceptions WHERE exception_type = 'ANTI_SPLIT' AND doc_id = $1`, b.ID), "1")

	big := post(site, vouchers, voucherBody("10500.01", nil), 201) // เหลือเงินสด 10,500
	site.raw("PUT", vouchers+big.ID+"/photos/"+uuid.NewString(), jpeg, 204)
	site.invalid("POST", vouchers+big.ID+"/submit", m{"version": big.Version}, "amount")

	var funds []struct{ ID, Balance, Cash string }
	acc.do("GET", "/api/v1/petty-cash/funds", nil, 200, &funds)
	equal(t, "fund", funds[0].Balance+"/"+funds[0].Cash, "17500/10500")
	count := "/api/v1/petty-cash/funds/" + funds[0].ID + "/counts"
	site.fails("POST", count, m{"counted": "10500", "note": ""}, 403, "FORBIDDEN")
	acc.invalid("POST", count, m{"counted": "10400", "note": ""}, "note")
	acc.do("POST", count, m{"counted": "10400", "note": "เศษเหรียญขาด"}, 204, nil)

	fill := m{"kind": "REPLENISHMENT", "wbsId": nil, "payee": "", "category": ""}
	r := post(site, vouchers, voucherBody("2500.01", fill), 201)
	site.invalid("POST", vouchers+r.ID+"/submit", m{"version": r.Version}, "amount")
	site.invalid("POST", "/api/v1/petty-cash/vouchers", voucherBody("1", fill), "kind")
	site.do("PUT", vouchers+r.ID, with(voucherBody("2500", fill), m{"version": r.Version}), 200, &r)
	site.submit(vouchers+r.ID, r.Version).check(t, "PENDING_APPROVAL", "23B 1:กิตติ ชัยวงศ์ 2:วิชัย เรืองเดช 3:วรรณา บัญชา")
	e.approveAll(vouchers + r.ID)
	equal(t, "balance", e.scalar(`SELECT balance::float8::text FROM finance.petty_cash_funds`), "20000")
	equal(t, "actual", spent(), "0/0/2500")
}

// ---- สิ้นเดือน

func months(n int) string {
	now := time.Now().In(db.Bangkok)
	return time.Date(now.Year(), now.Month()+time.Month(n), 1, 0, 0, 0, 0, time.UTC).Format(time.DateOnly)
}

func eacBody(period, left string) m {
	return m{"projectId": projectB, "period": period, "note": "", "lines": []m{{"wbsId": concrete, "toComplete": left, "note": ""}}}
}

func (e *env) approvedEAC(period, left string) document {
	e.t.Helper()
	c := e.login(costEng, false)
	d := post(c, eacs, eacBody(period, left), 201)
	c.submit(eacs+d.ID, d.Version)
	e.approveAll(eacs + d.ID)
	return c.get(eacs + d.ID)
}

type period struct {
	Status   string
	Actions  []string
	ReopenID string
	Projects []struct {
		ProjectCode, State                         string
		POCPct, Revenue, ContractBalance, POCCost  *string
		RecognizedLoss                             *string
		PreviousRevenue, Billing, ProvisionBalance string
	}
	Checks     []struct{ Code, Level string }
	Provisions []struct{ ID, Adjustment, Status string }
	ECL        []struct{ Bucket, Provision string }
}

func (c *client) period(p string) (d period) {
	c.env.t.Helper()
	c.do("GET", "/api/v1/accounting-periods/"+p, nil, 200, &d)
	return d
}

// TC-ACC-020, TC-ACC-021 และ TC-ACC-023
func TestMonthEnd(t *testing.T) {
	e := setup(t)
	acc, mgr, eng := e.login(accountant, false), e.login(accMgr, true), e.login(costEng, false)
	last, this := months(-1), months(0)
	run := "/api/v1/accounting-periods/" + last
	acc.fails("POST", run+"/recognize", nil, 422, "EAC_NOT_APPROVED")
	mgr.fails("POST", run+"/recognize", nil, 403, "FORBIDDEN")
	mgr.fails("POST", run+"/close", nil, 422, "PERIOD_NOT_READY")

	eng.invalid("POST", "/api/v1/eac-reviews", with(eacBody(last, "1"), m{"lines": []m{}}), "lines")
	d := post(eng, eacs, eacBody(last, "3500000"), 201) // ต้นทุนถึงวันนี้ 400,000 รวมเป็น 3,900,000 ขาดทุน 400,000
	eng.invalid("POST", "/api/v1/eac-reviews", eacBody(last, "1"), "period")
	eng.submit(eacs+d.ID, d.Version).check(t, "PENDING_APPROVAL", "16 1:วรรณา บัญชา 1:สุรชัย มั่นคง")
	mgr.approve(eacs+d.ID, "APPROVED")
	acc.fails("POST", run+"/recognize", nil, 422, "EAC_NOT_APPROVED") // ยังขาดผู้จัดการต้นทุน
	e.login(costMgr, true).approve(eacs+d.ID, "APPROVED")

	var p period
	acc.do("POST", run+"/recognize", nil, 200, &p)
	b := p.Projects[1]
	equal(t, "no contract", p.Projects[0].State, "NO_CONTRACT")
	equal(t, "POC", b.State+" "+*b.POCPct+" "+*b.Revenue+" "+*b.RecognizedLoss, "DONE 10.25641 358974.36 41025.64")
	equal(t, "provision", p.Provisions[0].Adjustment, "358974.36") // 400,000 - 41,025.64
	provision := "/api/v1/onerous-provisions/" + p.Provisions[0].ID
	acc.get(provision).check(t, "PENDING_APPROVAL", "17 1:วรรณา บัญชา 1:สุรชัย มั่นคง")
	mgr.fails("POST", run+"/close", nil, 422, "PERIOD_NOT_READY")
	acc.do("POST", run+"/recognize", nil, 200, nil) // รันซ้ำระหว่างรออนุมัติต้องไม่สร้างซ้ำ
	equal(t, "one provision", len(acc.period(last).Provisions), 1)
	e.approveAll(provision)

	// EAC ที่แก้หลังรันทำให้ต้องรันใหม่ แล้วปรับเฉพาะส่วนต่าง
	d = eng.get(eacs + d.ID)
	eng.do("PUT", eacs+d.ID, with(eacBody(last, "3600000"), m{"version": d.Version}), 200, &d)
	eng.submit(eacs+d.ID, d.Version)
	e.approveAll(eacs + d.ID)
	equal(t, "stale", acc.period(last).Projects[1].State, "STALE")
	acc.do("POST", run+"/recognize", nil, 200, &p)
	equal(t, "difference", p.Provisions[0].Adjustment, "91025.64") // สำรอง 450,000 จากที่มี 358,974.36
	equal(t, "status", acc.approveProvision(p.Provisions[0].ID), "APPROVED")

	mgr.do("POST", run+"/close", nil, 200, &p)
	equal(t, "closed", p.Status, "CLOSED")
	acc.fails("POST", run+"/recognize", nil, 422, "PERIOD_CLOSED")
	eng.fails("PUT", eacs+d.ID, with(eacBody(last, "1"), m{"version": eng.get(eacs + d.ID).Version}), 422, "PERIOD_CLOSED")
	e.login(costEng, false).fails("POST", run+"/reopen", m{"reason": "x"}, 403, "FORBIDDEN")
	mgr.fails("POST", "/api/v1/accounting-periods/"+this+"/close", nil, 422, "PERIOD_NOT_READY")
	// เดือนก่อนงวดที่ปิดถือว่าปิดด้วย
	equal(t, "older month", acc.period(months(-3)).Status, "CLOSED")

	// VO ทำให้กลับมามีกำไร ต้องกลับรายการสำรองในงวดถัดไป
	exec(t, e, `UPDATE project.client_contracts SET approved_vo_value = 1000000 WHERE project_id = $1`, projectB)
	e.approvedEAC(this, "3600000")
	acc.do("POST", "/api/v1/accounting-periods/"+this+"/recognize", nil, 200, &p)
	equal(t, "reversal", p.Provisions[0].Adjustment, "-450000")

	// TOA #25: ผู้จัดการบัญชีขอเปิดงวดเองไม่ได้โดยลำพัง
	acc.do("POST", run+"/reopen", m{"reason": "ลงบิลค่าไฟย้อนหลัง"}, 200, &p)
	reopen := "/api/v1/period-reopens/" + p.ReopenID
	acc.get(reopen).check(t, "PENDING_APPROVAL", "25 1:วรรณา บัญชา 1:ศิริพร ตั้งมั่น")
	mgr.approve(reopen, "APPROVED")
	equal(t, "still closed", mgr.period(last).Status, "CLOSED")
	e.login(cfo, true).approve(reopen, "APPROVED")
	equal(t, "reopened", mgr.period(last).Status, "REOPENED")
	acc.fails("POST", run+"/recognize", nil, 422, "LATER_RECOGNIZED")
	mgr.do("POST", run+"/close", nil, 200, nil)

	// ผู้จัดการบัญชีเป็นผู้ขอเอง ต้องมีคนอื่นอนุมัติแทน
	mgr.do("POST", run+"/reopen", m{"reason": "แก้ไขรายการ"}, 200, &p)
	for _, s := range mgr.get("/api/v1/period-reopens/" + p.ReopenID).Route.Slots {
		if s.Approver == "วรรณา บัญชา" {
			t.Error("requester may not approve (SOD-00)")
		}
	}
}

func (c *client) approveProvision(id string) string {
	c.env.t.Helper()
	c.env.approveAll("/api/v1/onerous-provisions/" + id)
	return c.get("/api/v1/onerous-provisions/" + id).Status
}

// ต้นทุนที่ไม่เข้า POC และที่ลงหลังงวดต้องไม่ถูกนับ และยอดวางบิลต้องกระทบ Contract Asset/Liability
func TestRecognitionSources(t *testing.T) {
	e := setup(t)
	acc := e.login(accountant, false)
	last := months(-1)
	ledger := `INSERT INTO cost.budget_ledger (project_id, wbs_id, event, source_type, source_id, delta_actual, exclude_from_poc, document_date, posting_date, created_by) VALUES ($1, $2, $3, 'TEST', gen_random_uuid(), $4, $5, $6, $6, $7)`
	exec(t, e, ledger, projectB, concrete, "REWORK", "20000", true, last, md)
	exec(t, e, ledger, projectB, concrete, "LATE", "30000", false, months(0), md)
	e.approvedEAC(last, "2450000") // POC cost 350,000 จาก 2,800,000 = 12.5%
	id := e.billed(billBody("ADVANCE", "350000", nil))
	e.billed(billBody("PROGRESS", "500000", nil))
	exec(t, e, `UPDATE finance.ar_billings SET posting_date = $2, due_date = $2 WHERE id = $1`, id, last)
	var p period
	acc.do("POST", "/api/v1/accounting-periods/"+last+"/recognize", nil, 200, &p)
	b := p.Projects[1]
	equal(t, "position", *b.POCCost+" "+*b.POCPct+" "+*b.Revenue+" "+b.Billing+" "+*b.ContractBalance, "350000 12.5 437500 350000 87500")
	equal(t, "ECL", fmt.Sprint(p.ECL), "[{D1_30 3745}]")
	equal(t, "provisions", len(p.Provisions), 0)
}

// ---- โอนงบ

// TOA #8
func TestBudgetTransfer(t *testing.T) {
	e := setup(t)
	p, eng := e.login(pm, false), e.login(costEng, false)
	body := func(to, wbs, amount string) m {
		return m{"fromProjectId": projectA, "fromWbsId": tiles, "toProjectId": to, "toWbsId": wbs, "amount": amount, "reason": "ราคาเหล็กขึ้น"}
	}
	p.invalid("POST", "/api/v1/budget-transfers", body(projectB, concrete, "1"), "toProjectId")
	p.invalid("POST", "/api/v1/budget-transfers", body(projectA, tiles, "1"), "toWbsId")
	eng.invalid("POST", "/api/v1/budget-transfers", body(projectA, rebar, "800000.01"), "amount")
	d := post(p, bt, body(projectA, rebar, "50000"), 201)
	p.submit(bt+d.ID, d.Version).check(t, "PENDING_APPROVAL", "8A 1:สุรชัย มั่นคง 1:วิชัย เรืองเดช")
	e.login(pmB, false).fails("GET", bt+d.ID, nil, 404, "NOT_FOUND")
	e.approveAll(bt + d.ID)
	control := func(project, wbs string) string {
		return e.scalar(`SELECT control_budget::float8::text FROM cost.project_budgets WHERE project_id = $1 AND wbs_id = $2`, project, wbs)
	}
	equal(t, "controls", control(projectA, tiles)+" "+control(projectA, rebar), "750000 2050000")

	cross := post(eng, bt, body(projectB, tiles, "750000"), 201) // ปลายทางยังไม่มีงบของ WBS นี้
	cross = eng.submit(bt+cross.ID, cross.Version)
	equal(t, "TOA", cross.Route.ToaCode, "8C")
	e.approveAll(bt + cross.ID)
	equal(t, "controls", control(projectA, tiles)+" "+control(projectB, tiles), "0 750000")
	equal(t, "ledger", e.scalar(`SELECT sum(delta_control)::float8::text FROM cost.budget_ledger WHERE source_type = 'BUDGET_TRANSFER'`), "0")
}

// ---- ยอดยกมา

type openingFile struct {
	Lines  []json.RawMessage
	Errors []struct {
		Row     int
		Message string
	}
}

// TC-MIG-024
func TestOpeningBalance(t *testing.T) {
	e := setup(t)
	acc := e.login(accountant, false)
	line := func(wbs, cost, committed string) m { return m{"wbsCode": wbs, "cost": cost, "committed": committed} }
	body := func(tb string, lines ...m) m {
		return m{"scope": "PROJECT", "projectId": projectC, "warehouseId": nil, "asOf": months(-1), "trialBalance": tb, "cumulativeBilling": "300000", "retentionHeld": "15000",
			"advanceBalance": "50000", "previousPocPct": "20", "lines": lines}
	}
	acc.invalid("POST", "/api/v1/opening-balances", body("0", line("03-100", "1", "0")), "projectId") // ยังไม่มีงบ
	exec(t, e, `INSERT INTO cost.project_budgets (project_id, wbs_id, control_budget) VALUES ($1, $2, 1000000), ($1, $3, 500000)`, projectC, concrete, rebar)
	acc.invalid("POST", "/api/v1/opening-balances", with(body("0", line("03-100", "1", "0")), m{"projectId": projectB, "lines": []m{line("05-100", "1", "0")}}), "lines.0.wbsCode")
	acc.invalid("POST", "/api/v1/opening-balances", body("200000", line("03-100", "200000", "1000000.01"), line("99-999", "0", "0")), "lines.0.committed", "lines.1.wbsCode")

	query := "?scope=PROJECT&projectId=" + projectC
	if file := acc.raw("GET", openings+"template"+query, nil, 200); !bytes.HasPrefix(file, []byte("PK")) {
		t.Error("template is not an xlsx file")
	}
	var parsed openingFile
	must(t, json.Unmarshal(acc.raw("POST", openings+"parse"+query, []byte("รหัส WBS,ต้นทุนสะสม,Committed ยกมา\n03-100,\"150,000\",100000\n05-100,50000,600000\n"), 200), &parsed))
	equal(t, "file", fmt.Sprint(len(parsed.Lines), len(parsed.Errors), parsed.Errors[0].Row), "0 1 3")
	must(t, json.Unmarshal(acc.raw("POST", openings+"parse"+query, []byte("wbs,ต้นทุนสะสม,Committed\n03-100,150000,100000\n05-100,50000,0\n"), 200), &parsed))
	equal(t, "file", fmt.Sprint(len(parsed.Lines), len(parsed.Errors)), "2 0")

	d := post(acc, openings, body("210000", line("03-100", "150000", "100000"), line("05-100", "50000", "0")), 201)
	acc.fails("POST", openings+d.ID+"/submit", m{"version": d.Version}, 422, "TRIAL_BALANCE_MISMATCH")
	acc.do("PUT", openings+d.ID, with(body("200000", line("03-100", "150000", "100000"), line("05-100", "50000", "0")), m{"version": d.Version}), 200, &d)
	acc.submit(openings+d.ID, d.Version).check(t, "PENDING_APPROVAL", "FR-5.6 1:วรรณา บัญชา 1:สุรชัย มั่นคง")
	spent := e.spent(projectC, concrete)
	e.login(accMgr, true).approve(openings+d.ID, "APPROVED")
	equal(t, "before all sign", spent(), "0/0/0")
	equal(t, "locked", e.login(costMgr, true).approve(openings+d.ID, "APPROVED").Status, "LOCKED")
	equal(t, "posted", spent(), "100000/0/150000")
	acc.invalid("POST", "/api/v1/opening-balances", body("200000", line("03-100", "200000", "0")), "projectId")

	hq := e.scalar(`SELECT id FROM inventory.warehouses WHERE kind = 'HQ'`)
	stock := func(house, wbs, item, qty string) m {
		return m{"scope": "STOCK", "projectId": nil, "warehouseId": house, "asOf": months(-1), "trialBalance": "40000", "cumulativeBilling": "0", "retentionHeld": "0", "advanceBalance": "0", "previousPocPct": "0",
			"lines": []m{{"wbsCode": wbs, "itemCode": item, "qty": qty, "value": "40000"}}}
	}
	acc.invalid("POST", "/api/v1/opening-balances", stock(hq, "", "TIL-060", "-5"), "lines.0.qty")
	acc.invalid("POST", "/api/v1/opening-balances", stock(hq, "", "CEM-001", "100"), "lines.0.itemCode") // มีความเคลื่อนไหวแล้ว
	d = post(acc, openings, stock(hq, "", "TIL-060", "100"), 201)
	acc.submit(openings+d.ID, d.Version).check(t, "PENDING_APPROVAL", "FR-5.6 1:วรรณา บัญชา 1:สุรชัย มั่นคง 1:ประเสริฐ คลังทอง")
	e.approveAll(openings + d.ID)
	equal(t, "stock", e.scalar(`SELECT on_hand::float8 || ' ' || total_value::float8 FROM inventory.stock_balances b JOIN inventory.items i ON i.id = b.item_id WHERE i.code = 'TIL-060' AND b.warehouse_id = $1`, hq), "100 40000")

	site := e.scalar(`SELECT id FROM inventory.warehouses WHERE project_id = $1`, projectA)
	spent = e.spent(projectA, tiles)
	d = post(acc, openings, stock(site, "09-300", "TIL-060", "100"), 201)
	acc.submit(openings+d.ID, d.Version)
	e.approveAll(openings + d.ID)
	equal(t, "uninstalled", spent(), "0/40000/0")
}

// ---- หนังสือค้ำประกัน

func TestGuaranteeReminder(t *testing.T) {
	e := setup(t)
	s := project.NewService(e.db, approval.NewService(e.db))
	remind := func(days, want int) {
		t.Helper()
		if days > 0 {
			exec(t, e, `UPDATE project.guarantees SET expires_on = $1::date + $2::int`, db.Today(), days)
		}
		n, err := s.RemindGuarantees(context.Background())
		must(t, err)
		equal(t, fmt.Sprintf("reminders at %d days", days), n, want)
	}
	remind(61, 0)
	remind(60, 1)
	remind(31, 0)
	remind(30, 1)
	remind(7, 1)
	remind(1, 0)
	var list []struct{ ID string }
	lead := e.login(seniorPM, true)
	lead.do("GET", "/api/v1/guarantees", nil, 200, &list)
	path := "/api/v1/guarantees/" + list[0].ID
	e.login(accountant, false).fails("PUT", path, m{"expiresOn": later, "releasedOn": nil}, 403, "FORBIDDEN")
	lead.do("PUT", path, m{"expiresOn": later, "releasedOn": nil}, 204, nil) // ต่ออายุแล้วเริ่มนับเตือนใหม่
	remind(20, 1)
	lead.do("PUT", path, m{"expiresOn": db.Today(), "releasedOn": db.Today()}, 204, nil)
	remind(0, 0)
}

// TC-CTL-029: ผู้จัดการบัญชีสร้างเองไม่ได้อนุมัติเอง และ MD ที่ชนกันส่งต่อ Co-MD
func TestPaymentSelfApproval(t *testing.T) {
	e := setup(t)
	vendor := e.payee("0105551000121")
	o, gr := e.received(vendor, 2000)
	exec(t, e, `INSERT INTO iam.role_permissions (role_code, resource, action) VALUES ('ACCOUNTING_MANAGER','ap_payment','CREATE'), ('MD','ap_payment','CREATE'), ('MD','ap_payment','UPDATE')`)
	inv := post(e.login(accountant, false), invoices, invoiceBody(o, gr, "INV-1", "2000", "400000", "28000"), 201)
	boss := e.login(md, true)
	d := post(boss, payments, payBody(vendor, inv.ID, "428000"), 201)
	boss.submit(payments+d.ID, d.Version).check(t, "PENDING_APPROVAL", "11B 1:วรรณา บัญชา 1:อรอนงค์ วัฒนกิจ")
	equal(t, "co-MD", e.login(coMD, true).approve(payments+d.ID, "APPROVED").Status, "PENDING_APPROVAL")
}
