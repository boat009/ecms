package app

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/shopspring/decimal"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/platform/crypt"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/procurement"
)

const (
	cement     = "40000000-0000-0000-0000-000000000001" // คลัง HQ มี 500 ถุง ถุงละ 120 บาท
	vendorA    = "70000000-0000-0000-0000-000000000001"
	vendorB    = "70000000-0000-0000-0000-000000000003"
	allApprove = "APPROVED"
)

var qc, whsOfficer, accountant = user(21), user(24), user(25)

type order struct {
	document
	Total     *string
	Committed string
	Revision  int
	Actions   []string
	Lines     []struct {
		ID, PRLineID, Qty, ReceivedQty string
		UnitPrice                      *string
	}
	Revisions []struct{ Revision int }
	Receipts  []struct{ ID, Status string }
	Budget    *struct{ Remaining, Required, OpenRequisitions string }
}

type buckets struct{ committed, uninstalled, actual decimal.Decimal }

// spent คืนยอดสามถังที่เปลี่ยนไปจากค่าเริ่มต้น
func (e *env) spent(project, wbs string) func() string {
	read := func() (b buckets) {
		must(e.t, e.owner.QueryRow(`SELECT committed::text, uninstalled::text, actual::text FROM cost.project_budgets WHERE project_id = $1 AND wbs_id = $2`, project, wbs).
			Scan(&b.committed, &b.uninstalled, &b.actual))
		return b
	}
	start := read()
	return func() string {
		b := read()
		return fmt.Sprintf("%s/%s/%s", b.committed.Sub(start.committed), b.uninstalled.Sub(start.uninstalled), b.actual.Sub(start.actual))
	}
}

func (e *env) scalar(query string, args ...any) string {
	e.t.Helper()
	var s string
	must(e.t, e.owner.QueryRow(query, args...).Scan(&s))
	return s
}

func equal[T comparable](t *testing.T, what string, got, want T) {
	t.Helper()
	if got != want {
		t.Fatalf("%s = %v, want %v", what, got, want)
	}
}

// approvedPR ขอเหล็กราคาอ้างอิง 200 บาท ผู้อนุมัติลงมติครบแล้ว คืน id ของใบและของบรรทัด
func (e *env) approvedPR(creator, wbs string, qty int) (id, line string) {
	e.t.Helper()
	p := e.login(creator, false).submitPR(wbs, qty)
	for _, who := range []string{pm, seniorPM, costMgr, md} {
		c := e.login(who, true)
		var got pr
		c.do("GET", "/api/v1/purchase-requisitions/"+p.ID, nil, 200, &got)
		if got.Route.CanDecide {
			c.decide(got, allApprove, "")
		}
	}
	equal(e.t, "PR status", e.scalar(`SELECT status FROM procurement.purchase_requisitions WHERE id = $1`, p.ID), "APPROVED")
	return p.ID, e.scalar(`SELECT id FROM procurement.pr_lines WHERE pr_id = $1`, p.ID)
}

func poBody(prID, line string, qty int, price string) m {
	return m{"prId": prID, "vendorId": vendorA, "paymentTerms": "เครดิต 30 วัน", "deliveryDate": later, "vatRate": 7, "singleSource": false,
		"lines":      []m{{"prLineId": line, "qty": fmt.Sprint(qty), "unitPrice": price}},
		"quotations": []m{{"vendorId": vendorB, "total": "99999999"}}}
}

func (c *client) order(id string) (o order) {
	c.env.t.Helper()
	c.do("GET", "/api/v1/purchase-orders/"+id, nil, 200, &o)
	return o
}

// approvedPO สั่งซื้อและอนุมัติครบ
func (e *env) approvedPO(body m) order {
	e.t.Helper()
	buy := e.login(buyer, false)
	var o order
	buy.do("POST", "/api/v1/purchase-orders", body, 201, &o)
	path := "/api/v1/purchase-orders/" + o.ID
	buy.submit(path, o.Version)
	e.approveAll(path)
	return buy.order(o.ID)
}

// approveAll ให้ทุกคนที่ถึงคิวลงมติจนจบเส้นทาง
func (e *env) approveAll(path string) {
	e.t.Helper()
	for range 2 {
		for _, who := range []string{pm, pmB, seniorPM, procMgr, whsMgr, costMgr, qsMgr, accMgr, cfo, md} {
			c := e.login(who, true)
			var d struct{ Route *struct{ CanDecide bool } }
			if status, _ := c.send("GET", path, nil, nil); status != 200 {
				continue
			}
			c.do("GET", path, nil, 200, &d)
			if d.Route != nil && d.Route.CanDecide {
				c.approve(path, allApprove)
			}
		}
	}
}

func receiptBody(o order, qty string, changes m) m {
	return with(m{"poId": o.ID, "kind": "RECEIPT", "deliveryNoteNo": "DN-1", "documentDate": db.Today(), "note": "", "substituteReason": "", "offline": false,
		"lines": []m{{"poLineId": o.Lines[0].ID, "qty": qty}}}, changes)
}

type receipt struct {
	ID, DocNo, Status, DocumentDate, PostingDate string
	Substitute, DelayedSync                      bool
	Lines                                        []struct{ Value *string }
	Exceptions                                   []struct {
		ID, ExcessQty string
		Resolution    *string
	}
}

// TC-PO-009
func TestPurchaseOrderAmendment(t *testing.T) {
	e := setup(t)
	prID, line := e.approvedPR(siteEng, tiles, 1600)
	spent := e.spent(projectA, tiles)
	o := e.approvedPO(poBody(prID, line, 1400, "200")) // 280,000
	equal(t, "status", o.Status, "APPROVED")
	equal(t, "route", o.approvers(), "3A 1:อนุชา จัดหา")
	equal(t, "buckets", spent(), "280000/0/0")

	buy := e.login(buyer, false)
	path := "/api/v1/purchase-orders/" + o.ID
	amend := with(poBody(prID, line, 1600, "200"), m{"version": o.Version})
	buy.invalid("POST", path+"/amend", amend, "reason")
	amend["reason"] = "เพิ่มจำนวน"
	buy.do("POST", path+"/amend", amend, 200, &o)
	equal(t, "status", o.Status, "PENDING_APPROVAL")
	equal(t, "route", o.approvers(), "3B 1:ธีรพงศ์ วัฒนกิจ 1:อนุชา จัดหา 1:วิชัย เรืองเดช")
	equal(t, "buckets while amending", spent(), "280000/0/0")
	e.login(siteStore, false).fails("POST", "/api/v1/goods-receipts", receiptBody(o, "1", nil), 409, "PO_NOT_RECEIVABLE")
	e.approveAll(path)
	o = buy.order(o.ID)
	equal(t, "status", o.Status, "APPROVED")
	equal(t, "revision", o.Revision, 1)
	equal(t, "buckets", spent(), "320000/0/0")

	// ไม่อนุมัติฉบับแก้ไข: กลับไปใช้ฉบับเดิม
	buy.do("POST", path+"/amend", with(poBody(prID, line, 1500, "210"), m{"version": o.Version, "reason": "ลอง"}), 200, &o)
	e.login(procMgr, true).approve(path, "REJECTED")
	o = buy.order(o.ID)
	equal(t, "status", o.Status, "APPROVED")
	equal(t, "restored total", *o.Total, "320000")
	equal(t, "buckets", spent(), "320000/0/0")
}

// TC-PO-010
func TestVoidAndShortClose(t *testing.T) {
	e := setup(t)
	prID, line := e.approvedPR(siteEng, tiles, 100)
	spent := e.spent(projectA, tiles)
	first := e.approvedPO(poBody(prID, line, 100, "200"))
	equal(t, "PR", e.scalar(`SELECT status FROM procurement.purchase_requisitions WHERE id = $1`, prID), "ORDERED")
	manager := e.login(buyer, false) // SRS 5.2: D ของ PO เป็นของ Senior Buyer
	manager.fails("POST", "/api/v1/purchase-orders/"+first.ID+"/short-close", m{"version": first.Version, "reason": "ปิด"}, 409, "PO_NOT_RECEIVED")
	manager.do("POST", "/api/v1/purchase-orders/"+first.ID+"/void", m{"version": first.Version, "reason": "ผู้ขายยกเลิก"}, 200, &first)
	equal(t, "status", first.Status, "VOIDED")
	equal(t, "buckets", spent(), "0/0/0")
	equal(t, "PR", e.scalar(`SELECT status FROM procurement.purchase_requisitions WHERE id = $1`, prID), "APPROVED")

	o := e.approvedPO(poBody(prID, line, 100, "200"))
	e.login(siteStore, false).do("POST", "/api/v1/goods-receipts", receiptBody(o, "60", nil), 201, nil)
	o = manager.order(o.ID)
	equal(t, "status", o.Status, "PARTIALLY_RECEIVED")
	equal(t, "buckets", spent(), "8000/12000/0")
	manager.fails("POST", "/api/v1/purchase-orders/"+o.ID+"/void", m{"version": o.Version, "reason": "ยกเลิก"}, 409, "PO_RECEIVED")
	e.login(procMgr, true).fails("POST", "/api/v1/purchase-orders/"+o.ID+"/short-close", m{"version": o.Version, "reason": "x"}, 403, "FORBIDDEN")
	manager.do("POST", "/api/v1/purchase-orders/"+o.ID+"/short-close", m{"version": o.Version, "reason": "ไม่รับส่วนที่เหลือ"}, 200, &o)
	equal(t, "status", o.Status, "SHORT_CLOSED")
	equal(t, "buckets", spent(), "0/12000/0")
}

func TestPurchaseOrderRules(t *testing.T) {
	e := setup(t)
	prID, line := e.approvedPR(siteEng, tiles, 100)
	buy := e.login(buyer, false)

	// จัดซื้ออาวุโสอ่านทะเบียนคู่ค้าไม่ได้ แต่ต้องเลือกผู้ขายได้ และไม่เห็นผู้รับเหมาช่วง
	var sellers []struct{ Code string }
	buy.do("GET", "/api/v1/purchase-orders/sellers", nil, 200, &sellers)
	if len(sellers) != 2 || sellers[0].Code != "V-DEMO-01" || sellers[1].Code != "V-DEMO-03" {
		t.Errorf("sellers = %+v", sellers)
	}
	e.login(siteStore, false).fails("GET", "/api/v1/purchase-orders/sellers", nil, 403, "FORBIDDEN")

	buy.invalid("POST", "/api/v1/purchase-orders", with(poBody(prID, line, 100, "200"), m{"quotations": []m{}}), "quotations")
	buy.invalid("POST", "/api/v1/purchase-orders", with(poBody(prID, line, 100, "200"), m{"singleSource": true, "singleSourceReason": ""}), "singleSourceReason")
	buy.invalid("POST", "/api/v1/purchase-orders", poBody(prID, line, 101, "200"), "lines.0.qty")
	buy.invalid("POST", "/api/v1/purchase-orders", with(poBody(prID, line, 1, "200"), m{"vendorId": "70000000-0000-0000-0000-000000000002"}), "vendorId")
	e.login(siteEng, false).fails("POST", "/api/v1/purchase-orders", poBody(prID, line, 1, "200"), 403, "FORBIDDEN")

	var o order
	buy.do("POST", "/api/v1/purchase-orders", poBody(prID, line, 60, "200"), 201, &o)
	buy.invalid("POST", "/api/v1/purchase-orders", poBody(prID, line, 41, "200"), "lines.0.qty") // ฉบับร่างก็กันจำนวนไว้
	if o.Budget == nil || o.Budget.Required != "12000" {
		t.Fatalf("budget = %+v", o.Budget)
	}
	var seen order
	e.login(siteStore, false).do("GET", "/api/v1/purchase-orders/"+o.ID, nil, 200, &seen)
	if seen.Total != nil || seen.Lines[0].UnitPrice != nil || seen.Budget != nil {
		t.Error("site store must not see prices (SRS 2.2)")
	}

	// PO ที่ทำให้ WBS เกินงบถูกบล็อก เพราะ TOA ไม่มีเส้นทางเกินงบของ PO
	other, otherLine := e.approvedPR(siteEng, rebar, 40) // 8,000 งบเหลือ 10,000
	buy.do("POST", "/api/v1/purchase-orders", poBody(other, otherLine, 40, "300"), 201, &o)
	buy.fails("POST", "/api/v1/purchase-orders/"+o.ID+"/submit", m{"version": o.Version}, 422, "OVER_BUDGET")
}

// กฎ Anti-Splitting ของ PO รวมยอดผู้ขายเดียวกัน
func TestPurchaseOrderAntiSplit(t *testing.T) {
	e := setup(t)
	prID, line := e.approvedPR(siteEng, tiles, 1800)
	e.approvedPO(poBody(prID, line, 900, "200"))
	buy := e.login(buyer, false)
	var o order
	buy.do("POST", "/api/v1/purchase-orders", poBody(prID, line, 900, "200"), 201, &o)
	d := buy.submit("/api/v1/purchase-orders/"+o.ID, o.Version)
	equal(t, "TOA", d.Route.ToaCode, "3B")
	equal(t, "exceptions", e.scalar(`SELECT count(*) FROM core.control_exceptions WHERE exception_type = 'ANTI_SPLIT' AND doc_type = 'PO'`), "1")
}

// TC-GR-011
func TestReceiverIsNotRequester(t *testing.T) {
	e := setup(t)
	prID, line := e.approvedPR(siteEng, tiles, 100)
	o := e.approvedPO(poBody(prID, line, 100, "200"))
	eng := e.login(siteEng, false)
	eng.fails("POST", "/api/v1/goods-receipts", receiptBody(o, "10", nil), 403, "SOD_02")
	e.login(buyer, false).fails("POST", "/api/v1/goods-receipts", receiptBody(o, "10", nil), 403, "FORBIDDEN")

	var list []struct {
		POID    string
		Blocked bool
	}
	eng.do("GET", "/api/v1/goods-receipts/receivable-orders", nil, 200, &list)
	if len(list) != 1 || !list[0].Blocked {
		t.Fatalf("receivable = %+v", list)
	}

	// QC รับแทนได้เมื่อให้เหตุผล และถูกบันทึกให้ผู้ตรวจสอบ
	inspector := e.login(qc, false)
	inspector.invalid("POST", "/api/v1/goods-receipts", receiptBody(o, "10", nil), "substituteReason")
	var g receipt
	inspector.do("POST", "/api/v1/goods-receipts", receiptBody(o, "10", m{"substituteReason": "สโตร์ลา"}), 201, &g)
	if !g.Substitute || g.Lines[0].Value != nil {
		t.Fatalf("receipt = %+v", g)
	}
	equal(t, "reviewer", e.scalar(`SELECT reviewer_role FROM core.control_exceptions WHERE exception_type = 'SUBSTITUTE_RECEIVER'`), "INTERNAL_AUDIT")
	e.login(pmB, false).fails("GET", "/api/v1/goods-receipts/"+g.ID, nil, 404, "NOT_FOUND")
}

func TestReceiptToleranceReturnAndExceptions(t *testing.T) {
	e := setup(t)
	exec(t, e, `UPDATE inventory.items SET qty_tolerance_pct = 5 WHERE id = $1`, steel)
	prID, line := e.approvedPR(siteEng, tiles, 100)
	spent := e.spent(projectA, tiles)
	o := e.approvedPO(poBody(prID, line, 100, "200"))
	store := e.login(siteStore, false)
	store.invalid("POST", "/api/v1/goods-receipts", receiptBody(o, "106", nil), "lines.0.qty")
	store.invalid("POST", "/api/v1/goods-receipts", receiptBody(o, "10", m{"documentDate": "2099-01-01"}), "documentDate")
	store.do("POST", "/api/v1/goods-receipts", receiptBody(o, "105", nil), 201, nil)
	equal(t, "buckets", spent(), "0/21000/0")
	equal(t, "status", e.login(buyer, false).order(o.ID).Status, "CLOSED")

	// คืนของ: PO กลับมาเปิด และ Committed กลับมาเฉพาะส่วนที่ยังขาด
	back := m{"kind": "VENDOR_RETURN", "note": "ของชำรุด"}
	store.invalid("POST", "/api/v1/goods-receipts", receiptBody(o, "106", back), "lines.0.qty")
	var g receipt
	store.do("POST", "/api/v1/goods-receipts", receiptBody(o, "15", back), 201, &g)
	equal(t, "buckets", spent(), "2000/18000/0")
	equal(t, "status", e.login(buyer, false).order(o.ID).Status, "PARTIALLY_RECEIVED")

	// ฉบับออฟไลน์: ส่วนเกินเข้าคิว ส่งซ้ำได้ใบเดิม
	offline := receiptBody(o, "20", m{"offline": true, "id": uuid.NewString(), "capture": capture(time.Now().Add(-48 * time.Hour))})
	store.do("POST", "/api/v1/goods-receipts", offline, 201, &g)
	if g.Status != "EXCEPTION" || !g.DelayedSync || len(g.Exceptions) != 1 || g.Exceptions[0].ExcessQty != "5" {
		t.Fatalf("receipt = %+v", g)
	}
	var again receipt
	store.do("POST", "/api/v1/goods-receipts", offline, 201, &again)
	equal(t, "retry", again.ID, g.ID)
	equal(t, "stock", e.scalar(`SELECT sum(on_hand)::float8::text FROM inventory.stock_balances b JOIN inventory.warehouses w ON w.id = b.warehouse_id WHERE w.project_id = $1`, projectA), "105")
	resolve := "/api/v1/goods-receipts/" + g.ID + "/exceptions/" + g.Exceptions[0].ID + "/resolve"
	store.fails("POST", resolve, m{"resolution": "AMEND_PO"}, 403, "FORBIDDEN")
	e.login(pm, false).do("POST", resolve, m{"resolution": "RETURN_TO_VENDOR"}, 200, &g)
	equal(t, "status", g.Status, "POSTED")
}

// NFR-1.2, 1.3: รูปหลักฐานจากกล้องในแอปและเวลาจากเครื่อง
func TestReceiptPhotos(t *testing.T) {
	e := setup(t)
	prID, line := e.approvedPR(siteEng, tiles, 100)
	o := e.approvedPO(poBody(prID, line, 100, "200"))
	store := e.login(siteStore, false)
	const path = "/api/v1/goods-receipts"

	body := receiptBody(o, "10", m{"offline": true, "id": uuid.NewString()})
	store.invalid("POST", path, body, "id")
	store.invalid("POST", path, with(body, m{"capture": m{"deviceCapturedAt": time.Now()}}), "lastServerSyncAt")
	moved := with(capture(time.Now().Add(-2*time.Hour)), m{"monotonicElapsedMs": 1000, "lastServerSyncAt": time.Now().Add(-time.Second)})
	var g struct {
		ID           string
		ClockSuspect bool
		DelayedSync  bool
		Photos       []struct {
			ID       string
			Latitude *float64
		}
	}
	store.do("POST", path, with(body, m{"capture": moved}), 201, &g)
	equal(t, "clock suspect", g.ClockSuspect, true)
	equal(t, "delayed", g.DelayedSync, false)

	photo := path + "/" + g.ID + "/photos/" + uuid.NewString()
	put := func(c *client, url string, meta m, status int, code string) {
		t.Helper()
		gotStatus, gotCode := c.upload(url, meta, jpeg)
		equal(t, "upload", fmt.Sprint(gotStatus, gotCode), fmt.Sprint(status, code))
	}
	put(store, photo, with(photoMeta(nil), m{"mockLocation": true}), 422, "MOCK_LOCATION")
	put(store, photo, photoMeta(uuid.NewString()), 422, "INVALID_INPUT")
	put(store, photo, photoMeta(nil), 204, "")
	put(store, photo, photoMeta(nil), 204, "") // ส่งซ้ำหลังสัญญาณหลุด
	put(e.login(siteEng, false), path+"/"+g.ID+"/photos/"+uuid.NewString(), photoMeta(nil), 403, "FORBIDDEN")
	put(e.login(pmB, false), path+"/"+g.ID+"/photos/"+uuid.NewString(), photoMeta(nil), 404, "NOT_FOUND")
	equal(t, "10 year evidence", e.scalar(`SELECT is_financial_evidence FROM core.attachments WHERE entity_type = 'GR' AND entity_id = $1`, g.ID), "true")

	for who, sees := range map[string]bool{siteStore: true, pm: true, siteEng: false} {
		c := e.login(who, false)
		c.do("GET", path+"/"+g.ID, nil, 200, &g)
		if len(g.Photos) != 1 || (g.Photos[0].Latitude != nil) != sees {
			t.Errorf("%s photos = %+v, sees location %v", who, g.Photos, sees)
		}
		c.do("GET", photo, nil, 200, nil)
	}
	e.login(pmB, false).fails("GET", photo, nil, 404, "NOT_FOUND")
}

// TC-ACC-023: วันที่เอกสารคงเดิม แต่ลงบัญชีในงวดที่เปิดอยู่
func TestReceiptAfterPeriodClose(t *testing.T) {
	e := setup(t)
	now := time.Now().In(db.Bangkok)
	last := now.AddDate(0, 0, -now.Day())
	exec(t, e, `INSERT INTO finance.accounting_periods (period, status) VALUES (date_trunc('month', $1::date), 'CLOSED')`, last.Format(time.DateOnly))
	prID, line := e.approvedPR(siteEng, tiles, 10)
	o := e.approvedPO(poBody(prID, line, 10, "200"))
	var g receipt
	e.login(siteStore, false).do("POST", "/api/v1/goods-receipts", receiptBody(o, "10", m{"documentDate": last.Format(time.DateOnly)}), 201, &g)
	equal(t, "document date", g.DocumentDate, last.Format(time.DateOnly))
	equal(t, "posting date", g.PostingDate, db.Today())
}

func hqBody(qty int) m {
	return m{"purpose": "เติมคลัง", "neededBy": later, "lines": []m{{"itemId": cement, "qty": fmt.Sprint(qty)}}}
}

func (e *env) hqConsumed() string {
	return e.scalar(`SELECT sum(consumed)::float8::text FROM cost.hq_inventory_budgets`)
}

// TC-PRC-007 และ TC-GR-011 ฝั่งคลัง HQ
func TestCentralReplenishment(t *testing.T) {
	e := setup(t)
	officer := e.login(whsOfficer, false)
	var d document
	officer.do("POST", "/api/v1/hq-requisitions", hqBody(1000), 201, &d) // 120,000
	path := "/api/v1/hq-requisitions/" + d.ID
	officer.submit(path, d.Version).check(t, "PENDING_APPROVAL", "1H-2 1:อนุชา จัดหา 1:ประเสริฐ คลังทอง")
	equal(t, "HQ budget", e.hqConsumed(), "120000")
	e.approveAll(path)

	line := e.scalar(`SELECT id FROM procurement.pr_lines WHERE pr_id = $1`, d.ID)
	o := e.approvedPO(poBody(d.ID, line, 1000, "110"))
	equal(t, "status", o.Status, "APPROVED")
	equal(t, "HQ budget", e.hqConsumed(), "110000")
	officer.fails("POST", "/api/v1/goods-receipts", receiptBody(o, "1000", nil), 403, "SOD_02")
	manager := e.login(whsMgr, true)
	manager.do("POST", "/api/v1/goods-receipts", receiptBody(o, "1000", m{"substituteReason": "มีเจ้าหน้าที่คนเดียว"}), 201, nil)
	equal(t, "reviewer", e.scalar(`SELECT reviewer_role FROM core.control_exceptions WHERE exception_type = 'SUBSTITUTE_RECEIVER'`), "CFO")
	equal(t, "stock", e.scalar(`SELECT on_hand::float8 || ' ' || total_value::float8 FROM inventory.stock_balances WHERE item_id = $1 AND wbs_id IS NULL`, cement), "1500 170000")
}

func TestReorderDraft(t *testing.T) {
	e := setup(t)
	purchasing := procurement.NewService(e.db, approval.NewService(e.db), crypt.NewTestKeyring(), nil)
	run := func() string {
		docNo, err := purchasing.DraftReorders(context.Background())
		must(t, err)
		return docNo
	}
	equal(t, "above reorder point", run(), "")
	exec(t, e, `UPDATE inventory.stock_balances SET reorder_point = 600 WHERE item_id = $1`, cement)
	if run() == "" {
		t.Fatal("no draft below the reorder point")
	}
	equal(t, "second run", run(), "")

	// ส่งใบที่ระบบสร้างโดยไม่แก้ ผู้ส่งยังรับของได้ (ทางเลือกสำรองของ SOD-02)
	officer := e.login(whsOfficer, false)
	var list []struct {
		ID       string
		BySystem bool
		Version  int
	}
	officer.do("GET", "/api/v1/hq-requisitions", nil, 200, &list)
	if len(list) != 1 || !list[0].BySystem {
		t.Fatalf("list = %+v", list)
	}
	path := "/api/v1/hq-requisitions/" + list[0].ID
	officer.submit(path, list[0].Version)
	e.approveAll(path)
	o := e.approvedPO(poBody(list[0].ID, e.scalar(`SELECT id FROM procurement.pr_lines WHERE pr_id = $1`, list[0].ID), 600, "120"))
	officer.do("POST", "/api/v1/goods-receipts", receiptBody(o, "600", nil), 201, nil)
}

func TestHQBudget(t *testing.T) {
	e := setup(t)
	manager := e.login(whsMgr, true)
	year := time.Now().Year() + 2
	var d document
	manager.do("POST", "/api/v1/hq-budgets", m{"year": year, "amount": "4000000"}, 201, &d)
	path := "/api/v1/hq-budgets/" + d.ID
	manager.submit(path, d.Version).check(t, "PENDING_APPROVAL", "30 1:ศิริพร ตั้งมั่น 2:ธีรพงศ์ วัฒนกิจ")
	e.approveAll(path)
	manager.do("GET", path, nil, 200, &d)
	equal(t, "status", d.Status, "APPROVED")
	e.login(siteEng, false).fails("GET", "/api/v1/hq-budgets", nil, 403, "FORBIDDEN")
	if status, _ := e.login(whsOfficer, false).send("POST", "/api/v1/hq-budgets", m{"year": year + 1, "amount": "1"}, http.Header{"Idempotency-Key": {"k"}}); status != 403 {
		t.Errorf("officer created a budget: %d", status)
	}
}
