package app

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/xuri/excelize/v2"

	"ecms/backend/internal/accounting"
	"ecms/backend/internal/approval"
	"ecms/backend/internal/gl"
	"ecms/backend/internal/integration"
	"ecms/backend/internal/oversight"
	"ecms/backend/internal/platform/blob"
	"ecms/backend/internal/platform/config"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/remote"
)

const (
	exports = "/api/v1/bank-exports/"
	batches = "/api/v1/gl/batches/"
)

// approvedPayment ทำใบจ่ายที่อนุมัติครบแล้ว
func (e *env) approvedPayment(vendor, invoice, amount string) string {
	e.t.Helper()
	acc := e.login(accountant, false)
	p := post(acc, payments, payBody(vendor, invoice, amount), 201)
	acc.submit(payments+p.ID, p.Version)
	e.approveAll(payments + p.ID)
	return p.ID
}

type bankExport struct {
	ID, DocNo, SHA256, Total string
	Paid                     int
	CanDownload, CanConfirm  bool
}

// FR-7.2, SOD-09: ส่งออกครั้งเดียว ไฟล์ตรงกับ SHA-256 แล้วจึงเป็น Paid
func TestBankExport(t *testing.T) {
	e := setup(t)
	acc := e.login(accountant, false)
	vendor := e.payee("0105551000121")
	o, gr := e.received(vendor, 1000)
	inv := post(acc, invoices, invoiceBody(o, gr, "INV-1", "1000", "200000", "14000"), 201)
	first, second := e.approvedPayment(vendor, inv.ID, "10000"), e.approvedPayment(vendor, inv.ID, "4000.50")
	draft := post(acc, payments, payBody(vendor, inv.ID, "1"), 201)

	acc.fails("POST", "/api/v1/bank-exports", m{"paymentIds": []string{first, draft.ID}}, 422, "NOT_APPROVED")
	exec(t, e, `UPDATE iam.users SET holds_bank_token = true WHERE id = $1`, accountant)
	acc.fails("POST", "/api/v1/bank-exports", m{"paymentIds": []string{first}}, 403, "SOD_09")
	exec(t, e, `UPDATE iam.users SET holds_bank_token = false WHERE id = $1`, accountant)
	e.login(cfo, true).fails("POST", "/api/v1/bank-exports", m{"paymentIds": []string{first}}, 403, "FORBIDDEN")

	var x bankExport
	acc.do("POST", "/api/v1/bank-exports", m{"paymentIds": []string{second, first, first}}, 201, &x)
	equal(t, "total", x.Total, "14000.5")
	file := acc.raw("GET", exports+x.ID+"/file", nil, 200)
	sum := sha256.Sum256(file)
	equal(t, "hash", hex.EncodeToString(sum[:]), x.SHA256)
	if !strings.Contains(string(file), "10000.00") || strings.Count(string(file), "\n") != 3 {
		t.Errorf("file = %s", file)
	}
	equal(t, "locked", acc.get(payments+first).Status, "EXPORTED_LOCKED")
	acc.fails("POST", "/api/v1/bank-exports", m{"paymentIds": []string{first}}, 409, "ALREADY_EXPORTED")
	e.login(cfo, true).raw("GET", exports+x.ID+"/file", nil, 403)
	e.login(pm, false).fails("GET", exports+x.ID, nil, 404, "NOT_FOUND")
	equal(t, "audited", e.scalar(`SELECT count(*)::text FROM core.audit_log WHERE action = 'DOWNLOAD' AND entity_id = '`+x.ID+`'`), "1")

	// ในที่เก็บไฟล์ต้องไม่มีเลขบัญชีแบบอ่านได้
	store, err := blob.Open(e.storage)
	must(t, err)
	f, err := store.Open(context.Background(), "bank-exports/"+x.ID)
	must(t, err)
	defer f.Close()
	var raw bytes.Buffer
	_, err = raw.ReadFrom(f)
	must(t, err)
	if bytes.Contains(raw.Bytes(), []byte("payment_no")) {
		t.Error("bank file is stored in plain text")
	}

	acc.invalid("POST", exports+x.ID+"/confirm-paid", m{"paymentIds": []string{first}, "paidOn": later, "reference": ""}, "paidOn")
	acc.do("POST", exports+x.ID+"/confirm-paid", m{"paymentIds": []string{first}, "paidOn": db.Today(), "reference": "SCB-1"}, 200, &x)
	equal(t, "paid", fmt.Sprint(x.Paid, x.CanConfirm), "1 true")
	acc.fails("POST", exports+x.ID+"/confirm-paid", m{"paymentIds": []string{first}, "paidOn": db.Today(), "reference": ""}, 409, "CHANGED")
	equal(t, "status", acc.get(payments+first).Status+" "+acc.get(payments+second).Status, "PAID EXPORTED_LOCKED")
}

func (e *env) mapAccounts() {
	e.t.Helper()
	var list []struct{ Event string }
	mgr := e.login(accMgr, true)
	mgr.do("GET", "/api/v1/gl/accounts", nil, 200, &list)
	var in []m
	for i, x := range list {
		in = append(in, m{"event": x.Event, "debit": fmt.Sprint(51000 + i), "credit": fmt.Sprint(21000 + i)})
	}
	mgr.do("PUT", "/api/v1/gl/accounts", in, 200, nil)
}

type glBatch struct {
	ID, DocNo, Status, Debit, Credit string
	Tries, Vouchers                  int
	ERPDebit                         *string
	Items                            []struct{ ID, SourceType, Status, Amount string }
	Actions                          []string
}

// fakeERP จำลอง ERP ที่กันรายการซ้ำด้วย jvUniqueId
type fakeERP struct {
	seen  map[string]bool
	calls int
	fail  func(call int) int // สถานะ HTTP ที่ตอบหลังรับข้อมูลแล้ว
}

func (f *fakeERP) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.calls++
	var in struct {
		TotalDebit, TotalCredit string
		Vouchers                []struct{ JVUniqueID string }
	}
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil || r.Header.Get("Authorization") != "Bearer erp-token" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var out []m
	for _, v := range in.Vouchers {
		f.seen[v.JVUniqueID] = true
		out = append(out, m{"jvUniqueId": v.JVUniqueID, "reference": "ERP-" + v.JVUniqueID[:5]})
	}
	if status := f.fail(f.calls); status != 200 {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`{"errorCode":"BAD_ACCOUNT","message":"account 51001 is closed"}`))
		return
	}
	_ = json.NewEncoder(w).Encode(m{"totalDebit": in.TotalDebit, "totalCredit": in.TotalCredit, "vouchers": out})
}

// TC-INT-027: ERP รับแล้วแต่คำตอบหาย ส่งใหม่ต้องไม่เกิดรายการซ้ำ
func TestGLBatchRetry(t *testing.T) {
	erp := &fakeERP{seen: map[string]bool{}, fail: func(call int) int {
		if call == 1 {
			return 504
		}
		return 200
	}}
	srv := httptest.NewServer(erp)
	defer srv.Close()
	external := config.External{ERP: remote.Endpoint{URL: srv.URL, Token: "erp-token"}}
	e := setupWith(t, external)
	ctx := context.Background()
	acc := e.login(accountant, false)
	vendor := e.payee("0105551000121")
	o, gr := e.received(vendor, 250)
	inv := post(acc, invoices, invoiceBody(o, gr, "INV-1", "250", "50000", "3500"), 201)

	acc.fails("POST", "/api/v1/gl/batches", m{}, 422, "NOTHING_TO_SEND") // ยังไม่กำหนดรหัสบัญชี
	equal(t, "nothing is saved", e.scalar(`SELECT count(*)::text FROM integration.gl_batches`), "0")
	acc.fails("PUT", "/api/v1/gl/accounts", []m{}, 403, "FORBIDDEN")
	e.mapAccounts()
	var b glBatch
	acc.do("POST", "/api/v1/gl/batches", m{}, 201, &b)
	equal(t, "balanced", b.Debit, b.Credit)
	equal(t, "value", b.Debit, "103500") // รับของ 50,000 ใบแจ้งหนี้ 53,500
	equal(t, "vouchers", b.Vouchers, 2)

	ledger := gl.NewService(e.db, external.ERP)
	id := uuid.MustParse(b.ID)
	if err := ledger.Send(ctx, id); err == nil {
		t.Fatal("HTTP 504 must be retried")
	}
	acc.do("GET", batches+b.ID, nil, 200, &b)
	equal(t, "after timeout", fmt.Sprint(b.Status, b.Tries), "READY1")
	must(t, ledger.Send(ctx, id))
	must(t, ledger.Send(ctx, id)) // ส่งสำเร็จแล้วต้องไม่เรียก ERP อีก
	equal(t, "calls", erp.calls, 2)
	equal(t, "no duplicates", len(erp.seen), 2)
	acc.do("GET", batches+b.ID, nil, 200, &b)
	equal(t, "posted", b.Status+" "+*b.ERPDebit+" "+b.Items[0].Status, "POSTED 103500 POSTED")
	acc.fails("POST", "/api/v1/gl/batches", m{}, 422, "NOTHING_TO_SEND")

	// ยกเลิกใบแจ้งหนี้หลังเข้า ERP ต้องได้ใบกลับรายการ
	acc.do("POST", invoices+inv.ID+"/cancel", m{"reason": "ยอดผิด", "version": inv.Version}, 200, nil)
	acc.do("POST", "/api/v1/gl/batches", m{}, 201, &b)
	equal(t, "reversal", fmt.Sprint(b.Vouchers, " ", b.Debit), "1 53500")
	equal(t, "net zero", e.scalar(`SELECT sum(l.debit - l.credit)::float8::text FROM finance.jv_lines l JOIN finance.journal_vouchers j ON j.id = l.jv_id WHERE j.source_type = 'AP_INVOICE' AND l.leg = 'DEBIT'`), "0")

	// ERP ปฏิเสธข้อมูล หยุดทันทีและให้คนแก้
	erp.fail = func(int) int { return 422 }
	must(t, ledger.Send(ctx, uuid.MustParse(b.ID)))
	acc.do("GET", batches+b.ID, nil, 200, &b)
	equal(t, "rejected", b.Status+" "+strings.Join(b.Actions, ","), "FAILED SEND")
	equal(t, "IT is told", e.scalar(`SELECT count(*)::text FROM core.notifications WHERE user_id = '`+admin+`' AND kind = 'ERP_FAILED'`), "2")
	erp.fail = func(int) int { return 200 }
	acc.do("POST", batches+b.ID+"/send", m{}, 200, nil)
	acc.fails("POST", batches+b.ID+"/send", m{}, 409, "ALREADY_QUEUED")
	must(t, ledger.Send(ctx, uuid.MustParse(b.ID)))
	equal(t, "sent", e.scalar(`SELECT status FROM integration.gl_batches WHERE id = '`+b.ID+`'`), "POSTED")
}

// FR-7.1: ลองใหม่สูงสุด 5 ครั้งแล้วหยุด
func TestGLBatchStopsAfterFiveTries(t *testing.T) {
	srv := httptest.NewServer(&fakeERP{seen: map[string]bool{}, fail: func(int) int { return 503 }})
	defer srv.Close()
	external := config.External{ERP: remote.Endpoint{URL: srv.URL, Token: "erp-token"}}
	e := setupWith(t, external)
	e.received(e.payee("0105551000121"), 10)
	e.mapAccounts()
	var b glBatch
	e.login(accountant, false).do("POST", "/api/v1/gl/batches", m{}, 201, &b)
	for range 5 {
		if err := gl.NewService(e.db, external.ERP).Send(context.Background(), uuid.MustParse(b.ID)); err == nil {
			t.Fatal("want error")
		}
	}
	e.login(accountant, false).do("GET", batches+b.ID, nil, 200, &b)
	equal(t, "stopped", fmt.Sprint(b.Status, b.Tries), "FAILED5")
}

// ไม่มี ERP: นำเข้าด้วยไฟล์แล้วยืนยันยอด งบทดลองต้องตรงกับทะเบียนย่อย (TC-RPT-028)
func TestManualGLAndTrialBalance(t *testing.T) {
	e := setup(t)
	acc, mgr := e.login(accountant, false), e.login(accMgr, true)
	vendor := e.payee("0105551000121")
	o, gr := e.received(vendor, 250)
	inv := post(acc, invoices, invoiceBody(o, gr, "INV-1", "250", "50000.40", "3500.03"), 201)
	paid := e.approvedPayment(vendor, inv.ID, "53500")
	var x bankExport
	acc.do("POST", "/api/v1/bank-exports", m{"paymentIds": []string{paid}}, 201, &x)
	acc.do("POST", exports+x.ID+"/confirm-paid", m{"paymentIds": []string{paid}, "paidOn": db.Today(), "reference": ""}, 200, nil)
	bill := e.billed(billBody("PROGRESS", "1050000", nil))
	acc.do("POST", billings+bill+"/receipts", m{"receivedOn": db.Today(), "amount": "100000", "wht": "3000", "reference": ""}, 201, nil)
	e.mapAccounts()

	var b glBatch
	acc.do("POST", "/api/v1/gl/batches", m{}, 201, &b)
	f, err := excelize.OpenReader(bytes.NewReader(acc.raw("GET", batches+b.ID+"/file", nil, 200)))
	must(t, err)
	rows, err := f.GetRows(f.GetSheetName(0))
	must(t, err)
	if len(rows) < 10 || rows[0][0] != "jv_unique_id" {
		t.Errorf("file has %d rows", len(rows))
	}
	acc.fails("POST", batches+b.ID+"/confirm", m{"debit": b.Debit, "credit": b.Credit}, 403, "FORBIDDEN")
	mgr.invalid("POST", batches+b.ID+"/confirm", m{"debit": "1", "credit": b.Credit}, "debit")
	mgr.do("POST", batches+b.ID+"/confirm", m{"debit": b.Debit, "credit": b.Credit}, 200, &b)
	equal(t, "posted", b.Status, "POSTED")

	r := acc.report("trial-balance", months(0), "")
	total := r.Tables[0].Total
	equal(t, "balanced", *total[3], *total[4])
	for _, row := range r.Tables[1].Rows {
		if *row[3] != "0.00" && *row[3] != "0" {
			t.Errorf("%s differs by %s (book %s, GL %s)", *row[0], *row[3], *row[1], *row[2])
		}
	}
}

type reportView struct {
	Closed bool
	Tables []struct {
		Rows  [][]*string
		Total []*string
	}
}

func (c *client) report(code, period, query string) (r reportView) {
	c.env.t.Helper()
	c.do("GET", "/api/v1/reports/"+code+"?period="+period+query, nil, 200, &r)
	return r
}

// FR-8.1: ทุกรายงานเปิดได้ทั้งหน้าเว็บและ Excel และ PM เห็นเฉพาะโครงการของตน
func TestReports(t *testing.T) {
	e := setup(t)
	e.received(e.payee("0105551000121"), 250)
	mgr, audit := e.login(accMgr, true), e.login(auditor, false)
	var list []struct {
		Code      string
		Quarterly bool
	}
	audit.do("GET", "/api/v1/reports", nil, 200, &list)
	equal(t, "auditor reports", len(list), 7)
	for _, x := range list {
		for _, project := range []string{"", "&projectId=" + projectA} {
			audit.report(x.Code, months(0), project)
			_, err := excelize.OpenReader(bytes.NewReader(audit.raw("GET", "/api/v1/reports/"+x.Code+"/file?period="+months(0)+project, nil, 200)))
			must(t, err)
		}
	}
	mgr.fails("GET", "/api/v1/reports/md-documents?period="+months(0), nil, 403, "FORBIDDEN")
	mgr.invalid("GET", "/api/v1/reports/wip?period="+months(1), nil, "period")
	e.login(siteEng, false).fails("GET", "/api/v1/reports/wip?period="+months(0), nil, 403, "FORBIDDEN")

	lead := e.login(pm, false)
	for _, row := range lead.report("cost-status", months(0), "").Tables[0].Rows {
		equal(t, "PM scope", *row[0], "P-2601")
	}
	lead.fails("GET", "/api/v1/reports/cost-status?projectId="+projectB+"&period="+months(0), nil, 404, "NOT_FOUND")

	// ของที่รับเดือนนี้ต้องไม่ย้อนไปอยู่ในรายงานเดือนก่อน
	find := func(period string) string {
		for _, row := range mgr.report("cost-status", period, "&projectId="+projectA).Tables[0].Rows {
			if *row[1] == "09-300" {
				return *row[5]
			}
		}
		return "none"
	}
	equal(t, "this month", find(months(0)), "50000.00")
	equal(t, "last month", find(months(-1)), "0.00")
	aging := mgr.report("inventory-aging", months(0), "&projectId="+projectA).Tables[0]
	equal(t, "stock value", *aging.Total[9], "50000.00")
}

// งบทดลองของงวดที่ปิดต้องมีรายได้ สำรอง และ ECL และ WIP ต้องแยก Physical % ออกจาก Cost-to-Cost %
func TestClosedPeriodReports(t *testing.T) {
	e := setup(t)
	last := months(-1)
	acc, mgr := e.login(accountant, false), e.login(accMgr, true)
	e.approvedEAC(last, "2400000") // 400,000 จาก 2,800,000
	run := "/api/v1/accounting-periods/" + last
	acc.do("POST", run+"/recognize", nil, 200, nil)
	mgr.do("POST", run+"/close", nil, 200, nil)
	r := mgr.report("wip", last, "&projectId="+projectB)
	row := r.Tables[0].Rows[0]
	equal(t, "wip", fmt.Sprint(r.Closed, *row[4], *row[5], *row[7], *row[9], row[6] == nil), "true400000.0014.29500000.00500000.00true")
	revenue := func() (out string) {
		for _, x := range mgr.report("trial-balance", last, "").Tables[1].Rows {
			if strings.HasPrefix(*x[0], "รายได้") {
				out = *x[1] + " " + *x[3]
			}
		}
		return out
	}
	equal(t, "revenue in GL", revenue(), "500000.00 0.00")

	// ปิดงวดซ้ำหลังเปิดใหม่ต้องไม่ลงรายได้ซ้ำ
	acc.do("POST", run+"/reopen", m{"reason": "ตรวจซ้ำ"}, 200, nil)
	e.approveAll("/api/v1/period-reopens/" + acc.period(last).ReopenID)
	mgr.do("POST", run+"/close", nil, 200, nil)
	equal(t, "still once", revenue(), "500000.00 0.00")
}

// FR-7.4: เลขภาษีไม่ครบหรือถูกปฏิเสธเป็น e-Tax Failed แก้แล้วส่งใหม่ได้
func TestETax(t *testing.T) {
	var status atomic.Int32
	status.Store(422)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if code := int(status.Load()); code != 200 {
			w.WriteHeader(code)
			_, _ = w.Write([]byte(`{"errorCode":"E101","message":"buyer not found"}`))
			return
		}
		_ = json.NewEncoder(w).Encode(m{"reference": "ETX-1", "signedPdf": []byte("%PDF-1.7"), "signedXml": []byte("<Invoice/>")})
	}))
	defer srv.Close()
	external := config.External{ETax: remote.Endpoint{URL: srv.URL}}
	e := setupWith(t, external)
	files, err := blob.Open(e.storage)
	must(t, err)
	books := accounting.NewService(e.db, approval.NewService(e.db), files, testKeys, external.ETax)
	run := func() error {
		return books.SubmitETax(context.Background(), uuid.MustParse(e.scalar(`SELECT id::text FROM integration.etax_submissions ORDER BY attempt DESC LIMIT 1`)))
	}
	exec(t, e, `UPDATE project.client_contracts SET client_tax_id = NULL WHERE id = $1`, contractB)
	acc := e.login(accountant, false)
	b := post(acc, billings, billBody("PROGRESS", "1050000", nil), 201)
	acc.submit(billings+b.ID, b.Version)
	e.approveAll(billings + b.ID)
	type view struct {
		Status      string
		CanSendETax bool
		ETax        *struct {
			Attempt   int
			Status    string
			ErrorCode *string
		}
	}
	get := func() (v view) { acc.do("GET", billings+b.ID, nil, 200, &v); return v }
	v := get()
	equal(t, "no tax id", v.Status+" "+*v.ETax.ErrorCode, "ETAX_FAILED INVALID_TAX_ID")
	acc.invalid("POST", billings+b.ID+"/etax", m{"clientTaxId": "123"}, "clientTaxId")
	acc.do("POST", billings+b.ID+"/etax", m{"clientTaxId": "0105551000121"}, 200, nil)
	equal(t, "waiting", get().Status, "APPROVED")
	acc.fails("POST", billings+b.ID+"/etax", m{"clientTaxId": "0105551000121"}, 409, "CHANGED")
	must(t, run())
	v = get()
	equal(t, "rejected", fmt.Sprint(v.Status, *v.ETax.ErrorCode, v.CanSendETax), "ETAX_FAILEDE101true")

	acc.do("POST", billings+b.ID+"/etax", m{"clientTaxId": "0105551000121"}, 200, nil)
	status.Store(503)
	if run() == nil {
		t.Error("gateway failure must be retried")
	}
	status.Store(200)
	must(t, run())
	equal(t, "issued", get().Status, "ETAX_ISSUED")
	equal(t, "pdf", string(acc.raw("GET", billings+b.ID+"/etax/pdf", nil, 200)), "%PDF-1.7")
	equal(t, "xml", string(acc.raw("GET", billings+b.ID+"/etax/xml", nil, 200)), "<Invoice/>")
	acc.do("POST", billings+b.ID+"/receipts", m{"receivedOn": db.Today(), "amount": "1", "wht": "0", "reference": ""}, 201, nil)
	equal(t, "received", get().Status, "PARTIALLY_PAID")
}

const hrSecret = "test-secret-test-secret-test-secret"

func (e *env) hr(body string, age time.Duration, secret string, want int) {
	e.t.Helper()
	stamp := strconv.FormatInt(time.Now().Add(-age).Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(stamp + "." + body))
	req, err := http.NewRequest("POST", e.url+"/api/v1/integrations/hr/events", strings.NewReader(body))
	must(e.t, err)
	req.Header.Set("X-HR-Timestamp", stamp)
	req.Header.Set("X-HR-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	res, err := http.DefaultClient.Do(req)
	must(e.t, err)
	res.Body.Close()
	if res.StatusCode != want {
		e.t.Fatalf("HR event %s = %d, want %d", body, res.StatusCode, want)
	}
}

// FR-7.3: พนักงานลาออกต้องหมดสิทธิ์ทันที ข้อมูลผิดต้องไม่ทับของเดิม
func TestHRFeed(t *testing.T) {
	var employees atomic.Value
	employees.Store(`{"employees":[]}`)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(employees.Load().(string))) }))
	defer srv.Close()
	external := config.External{HRWebhookSecret: hrSecret, HR: remote.Endpoint{URL: srv.URL}}
	e := setupWith(t, external)

	e.hr(`{}`, 0, "wrong", 401)
	e.hr(`{}`, 10*time.Minute, hrSecret, 401)
	worker := `{"eventId":"1","employeeId":"W900","name":"สมชาย ช่างปูน","kind":"LABOR","status":"ACTIVE","hourlyRate":"80","effectiveFrom":"2026-12-01"}`
	e.hr(worker, 0, hrSecret, 204)
	e.hr(worker, 0, hrSecret, 204)
	equal(t, "one event", e.scalar(`SELECT count(*)::text FROM integration.hr_events`), "1")
	equal(t, "worker", e.scalar(`SELECT display_name FROM site.workers WHERE employee_id = 'W900'`), "สมชาย ช่างปูน")
	e.hr(`{"eventId":"2","employeeId":"","name":"ว่าง","kind":"LABOR","status":"ACTIVE"}`, 0, hrSecret, 422)
	e.hr(`{"eventId":"3","employeeId":"W900","name":"","kind":"LABOR","status":"ACTIVE"}`, 0, hrSecret, 422)
	e.hr(`not json`, 0, hrSecret, 422)
	equal(t, "not overwritten", e.scalar(`SELECT display_name FROM site.workers WHERE employee_id = 'W900'`), "สมชาย ช่างปูน")
	equal(t, "IT is told", e.scalar(`SELECT count(*)::text FROM core.notifications WHERE user_id = '`+admin+`' AND kind = 'HR_REJECTED'`), "3")

	// E004 คือ Senior PM ที่กำลังรออนุมัติเอกสาร มี E005 เป็นผู้แทน
	acc, senior := e.login(accountant, false), e.login(seniorPM, true)
	bill := post(acc, billings, billBody("PROGRESS", "1050000", nil), 201)
	acc.submit(billings+bill.ID, bill.Version)
	exec(t, e, `INSERT INTO iam.delegations (role_code, from_user, to_user, valid_from, valid_until, reason, created_by) VALUES ('SENIOR_PM', $1, $2, now() + interval '1 day', now() + interval '9 days', 'ลาพัก', $1)`, seniorPM, seniorPM2)
	waiting := `SELECT count(*)::text FROM core.approval_slots WHERE status = 'WAITING' AND assigned_to = '`
	before := e.scalar(waiting + seniorPM + `'`)
	e.hr(`{"eventId":"4","employeeId":"E004","name":"มาลี ภูผา","kind":"STAFF","status":"TERMINATED"}`, 0, hrSecret, 204)
	senior.fails("GET", "/api/v1/me", nil, 401, "UNAUTHENTICATED")
	equal(t, "moved from "+before, e.scalar(waiting+seniorPM+`'`), "0")
	equal(t, "moved to the alternate", e.scalar(waiting+seniorPM2+`'`), before)
	equal(t, "delegations", e.scalar(`SELECT count(*)::text FROM iam.delegations WHERE revoked_at IS NULL AND from_user = '`+seniorPM+`'`), "0")

	feeds := integration.NewService(e.db, testKeys, external)
	ctx := context.Background()
	if feeds.Pull(ctx) == nil {
		t.Error("an empty list must not be accepted")
	}
	employees.Store(`{"employees":[{"employeeId":"W900","name":"สมชาย ช่างปูน","kind":"LABOR","status":"ACTIVE","hourlyRate":80,"effectiveFrom":"2026-12-01"},
		{"employeeId":"W901","name":"สมหญิง ช่างไม้","kind":"LABOR","status":"ACTIVE","hourlyRate":95.5,"effectiveFrom":"2026-12-01"},{"name":"ไม่มีรหัส"}]}`)
	must(t, feeds.Pull(ctx))
	must(t, feeds.Pull(ctx))
	equal(t, "only changes are kept", e.scalar(`SELECT string_agg(status, ',' ORDER BY status) FROM integration.hr_events WHERE channel = 'DAILY_BATCH'`), "APPLIED,REJECTED")

	var view struct {
		Systems []struct{ Connected bool }
		Events  []struct{ Status string }
	}
	e.login(admin, true).do("GET", "/api/v1/integrations", nil, 200, &view)
	equal(t, "events", len(view.Events), 7)
	e.login(accMgr, true).fails("GET", "/api/v1/integrations", nil, 403, "FORBIDDEN")
}

// SOD-02 และ NFR-3.2
func TestOversight(t *testing.T) {
	e := setup(t)
	add := `INSERT INTO core.control_exceptions (exception_type, doc_type, doc_id, reviewer_role, detail, raised_by) VALUES ('SUBSTITUTE_RECEIVER', 'GR', gen_random_uuid(), $1, '{"doc_no":"GR-1","reason":"ผู้รับลา"}', $2) RETURNING id::text`
	var own, other string
	must(t, e.owner.QueryRow(add, "CFO", cfo).Scan(&own))
	must(t, e.owner.QueryRow(add, "CFO", whsMgr).Scan(&other))
	boss, audit := e.login(cfo, true), e.login(auditor, false)
	path := "/api/v1/control-exceptions/"
	boss.fails("POST", path+own+"/review", m{"note": "ตรวจแล้ว"}, 403, "FORBIDDEN")
	boss.invalid("POST", path+other+"/review", m{"note": " "}, "note")
	audit.fails("POST", path+other+"/review", m{"note": "ตรวจแล้ว"}, 403, "FORBIDDEN")
	e.login(costMgr, true).fails("POST", path+other+"/review", m{"note": "ตรวจแล้ว"}, 404, "NOT_FOUND")
	boss.do("POST", path+other+"/review", m{"note": "ตรวจแล้ว"}, 204, nil)
	boss.fails("POST", path+other+"/review", m{"note": "อีกครั้ง"}, 409, "CHANGED")
	var seen []struct{ ID string }
	audit.do("GET", "/api/v1/control-exceptions", nil, 200, &seen)
	equal(t, "auditor sees all", len(seen), 2)

	watch := oversight.NewService(e.db)
	must(t, watch.OpenQuarter(context.Background()))
	must(t, watch.OpenQuarter(context.Background()))
	var list []struct {
		ID, RoleCode string
		IsSelf       bool
	}
	audit.do("GET", "/api/v1/access-reviews", nil, 200, &list)
	equal(t, "one row per role", fmt.Sprint(len(list)), e.scalar(`SELECT count(*)::text FROM iam.user_roles ur JOIN iam.users u ON u.id = ur.user_id AND u.status = 'ACTIVE' AND NOT u.is_system`))
	for _, x := range list {
		p := "/api/v1/access-reviews/" + x.ID + "/decide"
		switch {
		case x.IsSelf:
			audit.fails("POST", p, m{"decision": "KEEP"}, 403, "OWN_ACCESS")
		case x.RoleCode == "FOREMAN":
			e.login(admin, true).fails("POST", p, m{"decision": "KEEP"}, 403, "FORBIDDEN")
			audit.do("POST", p, m{"decision": "REVOKE"}, 204, nil)
			audit.fails("POST", p, m{"decision": "KEEP"}, 409, "CHANGED")
		}
	}
	equal(t, "admin is told", e.scalar(`SELECT count(*)::text FROM core.notifications WHERE user_id = '`+admin+`' AND kind = 'ACCESS_REVOKE'`), "1")
}
