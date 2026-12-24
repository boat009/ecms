package app

import (
	"testing"

	"ecms/backend/internal/platform/db"
)

const (
	subcontractor = "70000000-0000-0000-0000-000000000002" // เครดิต 15 วัน
	subcontracts  = "/api/v1/subcontracts/"
	ipcs          = "/api/v1/ipcs/"
	inspections   = "/api/v1/inspections/"
	variations    = "/api/v1/variation-orders/"
)

type subcontract struct {
	document
	Total, Certified, AdvanceLeft, RetentionHeld, RetentionReleasable *string
	Revision                                                          int
	OverBudget                                                        bool
	Actions                                                           []string
	Lines                                                             []struct{ ID, Amount, Certified string }
	Certificates                                                      []struct{ ID string }
}

type ipc struct {
	document
	Gross, Advance, Retention, VAT, WHT, Net *string
	DueDate                                  *string
	Lines                                    []struct{ Amount *string }
}

func subconBody(wbs, amount string) m {
	return m{"projectId": projectA, "vendorId": subcontractor, "scope": "งานปูกระเบื้องชั้น 1-3", "advancePct": "10", "retentionPct": "5", "vatPct": "7", "whtPct": "3",
		"warrantyUntil": later, "reason": "", "lines": []m{{"wbsId": wbs, "description": "ปูกระเบื้อง", "amount": amount}}}
}

func (c *client) subcontract(id string) (d subcontract) {
	c.env.t.Helper()
	c.do("GET", subcontracts+id, nil, 200, &d)
	return d
}

func (e *env) approvedSubcontract(body m) subcontract {
	e.t.Helper()
	qs := e.login(seniorQS, false)
	var d subcontract
	qs.do("POST", "/api/v1/subcontracts", body, 201, &d)
	qs.submit(subcontracts+d.ID, d.Version)
	e.approveAll(subcontracts + d.ID)
	return qs.subcontract(d.ID)
}

// inspected ให้ QC ตรวจงานของสัญญาและ PM อนุมัติผล
func (e *env) inspected(contract, result string) string {
	e.t.Helper()
	inspector := e.login(qc, false)
	var d document
	inspector.do("POST", "/api/v1/inspections", m{"purpose": "SUBCON_WORK", "projectId": projectA, "contractId": contract, "description": "ปูกระเบื้องชั้น 1", "result": result, "note": "ร่องไม่ได้แนว"}, 201, &d)
	inspector.submit(inspections+d.ID, d.Version)
	e.login(pm, false).approve(inspections+d.ID, allApprove)
	return d.ID
}

func ipcBody(d subcontract, inspection any, pct string) m {
	return m{"contractId": d.ID, "inspectionId": inspection, "documentDate": db.Today(), "note": "", "lines": []m{{"contractLineId": d.Lines[0].ID, "cumulativePct": pct}}}
}

// TC-SUB-013 ตามตัวเลขใน SRS FR-3.6
func TestSubcontractorCertificate(t *testing.T) {
	e := setup(t)
	spent := e.spent(projectA, tiles)
	d := e.approvedSubcontract(subconBody(tiles, "400000"))
	equal(t, "contract", d.Status, "APPROVED")
	equal(t, "buckets", spent(), "400000/0/0")

	site := e.login(siteEng, false)
	var p ipc
	site.do("POST", "/api/v1/ipcs", ipcBody(d, nil, "50"), 201, &p)
	if p.Gross != nil || p.Net != nil || p.Lines[0].Amount != nil {
		t.Error("site engineer must not see amounts (SRS 2.2)")
	}
	site.fails("POST", ipcs+p.ID+"/submit", m{"version": p.Version}, 422, "QC_REQUIRED")
	site.fails("POST", "/api/v1/ipcs", ipcBody(d, nil, "60"), 409, "IPC_OPEN")

	passed := e.inspected(d.ID, "PASSED")
	site.do("PUT", ipcs+p.ID, with(ipcBody(d, passed, "50"), m{"version": p.Version}), 200, &p)
	// NCR ที่ยังเปิดบล็อกทั้งสัญญา แม้งวดนี้มีผลตรวจที่ผ่าน
	ncr := e.inspected(d.ID, "FAILED")
	site.fails("POST", ipcs+p.ID+"/submit", m{"version": p.Version}, 422, "NCR_OPEN")
	inspector := e.login(qc, false)
	var q document
	inspector.do("GET", inspections+ncr, nil, 200, &q)
	equal(t, "failed inspection", q.Status, "NCR_OPEN")
	inspector.invalid("POST", inspections+ncr+"/close-ncr", m{"correctiveAction": "", "version": q.Version}, "correctiveAction")
	inspector.do("POST", inspections+ncr+"/close-ncr", m{"correctiveAction": "รื้อและปูใหม่ 12 ตร.ม.", "version": q.Version}, 200, &q)
	equal(t, "closed", q.Status, "NCR_CLOSED")

	site.submit(ipcs+p.ID, p.Version)
	fin := e.login(accMgr, true)
	fin.do("GET", ipcs+p.ID, nil, 200, &p)
	p.check(t, "PENDING_APPROVAL", "7A 1:กิตติ ชัยวงศ์ 2:วรรณา บัญชา")
	equal(t, "gross", *p.Gross, "200000")
	equal(t, "net", *p.Net, "177200")
	e.approveAll(ipcs + p.ID)
	fin.do("GET", ipcs+p.ID, nil, 200, &p)
	equal(t, "IPC", p.Status, "POSTED_TO_AP")
	equal(t, "buckets", spent(), "200000/0/200000")
	equal(t, "AP", e.scalar(`SELECT net_amount::float8 || '/' || vat_amount::float8 || '/' || wht_amount::float8 || '/' || due_date - document_date || '/' || match_status FROM finance.ap_invoices`), "170000/12600/5400/15/MATCHED")

	d = e.login(seniorQS, false).subcontract(d.ID)
	equal(t, "contract", d.Status, "PARTIALLY_CERTIFIED")
	equal(t, "advance left", *d.AdvanceLeft, "20000")
	equal(t, "retention", *d.RetentionHeld, "10000")

	// งวดถัดไปต้องมากกว่าผลงานเดิม และใช้ผลตรวจเดิมซ้ำไม่ได้
	site.invalid("POST", "/api/v1/ipcs", ipcBody(d, nil, "50"), "lines.0.cumulativePct")
	status, _ := site.send("POST", "/api/v1/ipcs", ipcBody(d, passed, "100"), map[string][]string{"Idempotency-Key": {"again"}})
	if status == 201 {
		t.Error("one inspection was used by two certificates")
	}
	site.do("POST", "/api/v1/ipcs", ipcBody(d, ncr, "100"), 201, &p)
	site.submit(ipcs+p.ID, p.Version)
	e.approveAll(ipcs + p.ID)
	equal(t, "buckets", spent(), "0/0/400000")
	equal(t, "contract", e.login(seniorQS, false).subcontract(d.ID).Status, "CLOSED")

	// คืนเงินประกันได้หลังพ้นประกันเท่านั้น (TOA #12)
	acc := e.login(accountant, false)
	release := m{"amount": "20000", "note": ""}
	acc.fails("POST", subcontracts+d.ID+"/retention-releases", release, 422, "WARRANTY_NOT_DUE")
	exec(t, e, `UPDATE subcon.contracts SET warranty_until = current_date - 1`)
	acc.invalid("POST", subcontracts+d.ID+"/retention-releases", m{"amount": "20000.01", "note": ""}, "amount")
	var ret document
	acc.do("POST", subcontracts+d.ID+"/retention-releases", release, 201, &ret)
	path := "/api/v1/retention-releases/" + ret.ID
	acc.submit(path, ret.Version).check(t, "PENDING_APPROVAL", "12A 1:กิตติ ชัยวงศ์ 2:วรรณา บัญชา 2:วิชัย เรืองเดช")
	acc.invalid("POST", subcontracts+d.ID+"/retention-releases", m{"amount": "1", "note": ""}, "amount")
	e.approveAll(path)
	equal(t, "retention AP", e.scalar(`SELECT net_amount::float8::text FROM finance.ap_invoices WHERE retention_release_id = $1`, ret.ID), "20000")
	equal(t, "buckets", spent(), "0/0/400000")
}

func TestSubcontractLifecycle(t *testing.T) {
	e := setup(t)
	spent := e.spent(projectA, tiles)
	qs, buy := e.login(seniorQS, false), e.login(buyer, false)
	qs.invalid("POST", "/api/v1/subcontracts", with(subconBody(tiles, "0"), m{"warrantyUntil": nil}), "lines.0.amount", "warrantyUntil")
	e.login(siteEng, false).fails("GET", "/api/v1/subcontracts", nil, 403, "FORBIDDEN")

	// PM ขอสัญญาได้ แต่ Senior QS เป็นผู้ส่ง
	manager := e.login(pm, false)
	var draft subcontract
	manager.do("POST", "/api/v1/subcontracts", subconBody(tiles, "100000"), 201, &draft)
	manager.fails("POST", subcontracts+draft.ID+"/submit", m{"version": draft.Version}, 403, "FORBIDDEN")
	e.login(pmB, false).fails("GET", subcontracts+draft.ID, nil, 404, "NOT_FOUND")

	// เกินงบต้องไป TOA #6 และจบที่ MD
	over := subconBody(rebar, "50000")
	var o subcontract
	qs.do("POST", "/api/v1/subcontracts", over, 201, &o)
	qs.submit(subcontracts+o.ID, o.Version)
	o = qs.subcontract(o.ID)
	equal(t, "route", o.Route.ToaCode, "6")
	equal(t, "over budget", o.OverBudget, true)

	d := e.approvedSubcontract(subconBody(tiles, "400000"))
	// แก้สัญญาแล้วถูกปฏิเสธ ต้องกลับไปใช้ฉบับเดิมทั้งมูลค่าและงบ
	amend := func(amount string) subcontract {
		t.Helper()
		d = qs.subcontract(d.ID)
		body := with(subconBody(tiles, amount), m{"version": d.Version, "reason": "เพิ่มพื้นที่"})
		body["lines"].([]m)[0]["id"] = d.Lines[0].ID
		qs.do("POST", subcontracts+d.ID+"/amend", body, 200, &d)
		return qs.subcontract(d.ID)
	}
	d = amend("600000")
	equal(t, "amendment", d.Status, "PENDING_APPROVAL")
	d2 := e.login(seniorPM, true).approve(subcontracts+d.ID, "REJECTED")
	equal(t, "after reject", d2.Status, "APPROVED")
	equal(t, "total", *qs.subcontract(d.ID).Total, "400000")
	equal(t, "buckets", spent(), "400000/0/0")
	amend("600000")
	e.approveAll(subcontracts + d.ID)
	d = qs.subcontract(d.ID)
	equal(t, "total", *d.Total, "600000")
	equal(t, "buckets", spent(), "600000/0/0")

	// ยังไม่เบิกงวดใช้ Void เบิกแล้วใช้ Short-Close
	buy.fails("POST", subcontracts+d.ID+"/short-close", m{"version": d.Version, "reason": "ผู้รับเหมาทิ้งงาน"}, 409, "CONTRACT_NOT_CERTIFIED")
	var p ipc
	site := e.login(siteEng, false)
	site.do("POST", "/api/v1/ipcs", ipcBody(d, e.inspected(d.ID, "PASSED"), "25"), 201, &p)
	site.submit(ipcs+p.ID, p.Version)
	buy.fails("POST", subcontracts+d.ID+"/void", m{"version": d.Version, "reason": "x"}, 409, "IPC_OPEN")
	e.approveAll(ipcs + p.ID)
	d = qs.subcontract(d.ID)
	buy.fails("POST", subcontracts+d.ID+"/void", m{"version": d.Version, "reason": "x"}, 409, "CONTRACT_CERTIFIED")
	buy.do("POST", subcontracts+d.ID+"/short-close", m{"version": d.Version, "reason": "ผู้รับเหมาทิ้งงาน"}, 200, &d)
	equal(t, "closed", d.Status, "SHORT_CLOSED")
	equal(t, "buckets", spent(), "0/0/150000")
}

type variation struct {
	document
	Selling, Control, Estimate *string
	EstimateApproved           bool
	Actions                    []string
	ClaimRoute                 *struct{ ToaCode string }
}

func voBody(kind, wbs, selling, control string, days int) m {
	return m{"projectId": projectB, "kind": kind, "reason": "ลูกค้าขอเปลี่ยนแบบ", "deliveryDays": days, "lines": []m{{"wbsId": wbs, "description": "งานเปลี่ยนแบบ", "selling": selling, "control": control}}}
}

func (e *env) sentVO(body m) variation {
	e.t.Helper()
	qs := e.login(seniorQS, false)
	var v variation
	qs.do("POST", "/api/v1/variation-orders", body, 201, &v)
	qs.submit(variations+v.ID, v.Version)
	e.approveAll(variations + v.ID)
	qs.do("GET", variations+v.ID, nil, 200, &v)
	return v
}

func (e *env) contractB() string {
	return e.scalar(`SELECT approved_vo_value::float8 || ' ' || delivery_date FROM project.client_contracts WHERE project_id = $1`, projectB)
}

func answer(approved bool, version int) m {
	return m{"approved": approved, "decidedOn": db.Today(), "reference": "หนังสือลูกค้า 12/2569", "note": "ตกลงราคาไม่ได้", "version": version}
}

// TC-VO-018 และ TOA #9, #21
func TestVariationOrder(t *testing.T) {
	e := setup(t)
	qs := e.login(seniorQS, false)
	control := func() string {
		return e.scalar(`SELECT control_budget::float8::text FROM cost.project_budgets WHERE project_id = $1 AND wbs_id = $2`, projectB, concrete)
	}

	v := e.sentVO(voBody("ADDITION", concrete, "300000", "250000", 0))
	equal(t, "TOA", v.Route.ToaCode, "9A")
	equal(t, "status", v.Status, "SUBMITTED_TO_CLIENT")
	equal(t, "control before client", control(), "3000000")

	// Unapproved VO นับประมาณการได้หลังอนุมัติตาม TOA #21
	qs.invalid("POST", variations+v.ID+"/claim", m{"estimate": "300000.01", "basis": "อีเมลลูกค้า", "version": v.Version}, "estimate")
	qs.do("POST", variations+v.ID+"/claim", m{"estimate": "300000", "basis": "อีเมลลูกค้ายืนยันให้ทำงาน", "version": v.Version}, 200, &v)
	equal(t, "claim TOA", v.ClaimRoute.ToaCode, "21")
	equal(t, "not yet", v.EstimateApproved, false)
	e.approveClaim(v.ID)
	qs.do("GET", variations+v.ID, nil, 200, &v)
	equal(t, "claim approved", v.EstimateApproved, true)
	equal(t, "claim status", v.Status, "UNAPPROVED_CLAIM")
	qs.do("POST", variations+v.ID+"/client-decision", answer(true, v.Version), 200, &v)
	equal(t, "status", v.Status, "CLIENT_APPROVED")
	equal(t, "control", control(), "3250000")
	equal(t, "contract", e.contractB(), "300000 2027-04-30")

	// กระทบวันส่งมอบต้องถึง MD แม้ยอดต่ำ
	late := e.sentVO(voBody("ADDITION", tiles, "10000", "8000", 14))
	equal(t, "TOA", late.Route.ToaCode, "9B")
	e.login(pmB, false).do("POST", variations+late.ID+"/client-decision", answer(true, late.Version), 200, nil)
	equal(t, "contract", e.contractB(), "310000 2027-05-14")

	// งานลดจนงบต่ำกว่ายอดที่ใช้ไปแล้ว (900,000) ต้องถูกบล็อก
	var cut variation
	qs.do("POST", "/api/v1/variation-orders", voBody("OMISSION", concrete, "2500000", "2400000", 0), 201, &cut)
	qs.fails("POST", variations+cut.ID+"/submit", m{"version": cut.Version}, 422, "BUDGET_BELOW_SPENT")
	small := e.sentVO(voBody("OMISSION", concrete, "200000", "150000", 0))
	equal(t, "negative", *small.Selling, "-200000")
	qs.do("POST", variations+small.ID+"/client-decision", answer(true, small.Version), 200, nil)
	equal(t, "control", control(), "3100000")
	equal(t, "contract", e.contractB(), "110000 2027-05-14")

	refused := e.sentVO(voBody("ADDITION", concrete, "1000", "900", 0))
	qs.do("POST", variations+refused.ID+"/client-decision", answer(false, refused.Version), 200, &refused)
	equal(t, "status", refused.Status, "CLIENT_REJECTED")
	equal(t, "control", control(), "3100000")
}

func (e *env) approveClaim(id string) {
	e.t.Helper()
	for range 2 {
		for _, who := range []string{qsMgr, seniorPM, accMgr, md} {
			c := e.login(who, true)
			var d struct {
				ClaimRoute struct {
					ID        string
					CanDecide bool
				}
			}
			c.do("GET", variations+id, nil, 200, &d)
			if d.ClaimRoute.CanDecide {
				c.do("POST", "/api/v1/approvals/"+d.ClaimRoute.ID+"/decision", m{"decision": allApprove, "comment": ""}, 200, nil)
			}
		}
	}
}

func TestReworkAndSiteVO(t *testing.T) {
	e := setup(t)
	spent := e.spent(projectA, tiles)
	site, qs := e.login(siteEng, false), e.login(seniorQS, false)

	// หน้างานขอได้โดยไม่เห็นราคา QS ใส่ราคาและส่ง
	body := with(voBody("REWORK", tiles, "0", "25000", 0), m{"projectId": projectA})
	var v variation
	site.do("POST", "/api/v1/variation-orders", body, 201, &v)
	if v.Control != nil || v.Selling != nil {
		t.Error("site engineer must not see amounts")
	}
	e.login(foreman, false).fails("GET", variations+v.ID, nil, 404, "NOT_FOUND")
	qs.do("PUT", variations+v.ID, with(body, m{"version": v.Version}), 200, &v)
	qs.submit(variations+v.ID, v.Version)
	qs.do("GET", variations+v.ID, nil, 200, &v)
	equal(t, "TOA", v.Route.ToaCode, "10A")
	e.approveAll(variations + v.ID)
	qs.do("GET", variations+v.ID, nil, 200, &v)
	equal(t, "status", v.Status, "APPROVED")
	equal(t, "buckets", spent(), "0/0/25000")
	equal(t, "excluded", e.scalar(`SELECT exclude_from_poc::text FROM cost.budget_ledger WHERE event = 'REWORK'`), "true")

	// โครงการ A ยังไม่มีสัญญาลูกค้าที่อนุมัติ
	add := with(voBody("ADDITION", tiles, "100", "90", 0), m{"projectId": projectA})
	v = e.sentVO(add)
	qs.fails("POST", variations+v.ID+"/client-decision", answer(true, v.Version), 422, "NO_CONTRACT")
}
