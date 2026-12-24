package app

import (
	"context"
	"encoding/json"
	"slices"
	"strconv"
	"testing"

	"ecms/backend/internal/seed"
)

var (
	comd, audit1 = user(2), user(16)
	day0         = day(0)
)

type toaRole struct {
	Role        string `json:"role"`
	Destination bool   `json:"destination"`
}

type toaGroup struct {
	DocType string `json:"docType"`
	Variant string `json:"variant"`
	Locked  bool   `json:"locked"`
	Bands   []struct {
		Code  string      `json:"code"`
		UpTo  *string     `json:"upTo"`
		Steps [][]toaRole `json:"steps"`
	} `json:"bands"`
}

type toaDoc struct {
	document
	Groups  []toaGroup
	Changed []string
}

func (d *toaDoc) group(t *testing.T, docType, variant string) (int, *toaGroup) {
	t.Helper()
	i := slices.IndexFunc(d.Groups, func(g toaGroup) bool { return g.DocType == docType && g.Variant == variant })
	if i < 0 {
		t.Fatalf("no group %s/%s", docType, variant)
	}
	return i, &d.Groups[i]
}

func (d *toaDoc) body(reason string) m {
	return m{"name": "ปรับวงเงิน", "reason": reason, "groups": d.Groups, "version": d.Version}
}

const (
	changesPath = "/api/v1/settings/parameter-changes"
	toaPath     = "/api/v1/settings/toa-versions"
	usersPath   = "/api/v1/settings/users"
)

func TestParameterChangeNeedsMD(t *testing.T) {
	e := setup(t)
	it, boss := e.login(admin, true), e.login(md, true)
	body := m{"key": "anti_split_window_days", "value": 14, "reason": "นโยบายใหม่"}

	e.login(cfo, true).fails("POST", changesPath, body, 403, "FORBIDDEN")
	e.login(pm, false).fails("GET", "/api/v1/settings/parameters", nil, 403, "FORBIDDEN")
	it.invalid("POST", changesPath, with(body, m{"value": 0, "reason": ""}), "value", "reason")
	it.invalid("POST", changesPath, with(body, m{"value": 7}), "value")
	it.invalid("POST", changesPath, with(body, m{"key": "hq_gr_exception_copy_role", "value": "CFO"}), "key")
	it.invalid("POST", changesPath, m{"key": "hq_gr_exception_reviewer_role", "value": "WAREHOUSE_MANAGER", "reason": "x"}, "value")
	it.invalid("POST", changesPath, m{"key": "ecl_loss_rates", "value": m{"CURRENT": 0}, "reason": "x"}, "value")
	it.invalid("POST", changesPath, m{"key": "approval_sla_hours", "value": m{"PO": []int{48, 24}}, "reason": "x"}, "value")
	it.invalid("POST", changesPath, m{"key": "match_price_tolerance_pct", "value": nil, "reason": "x"}, "value")
	it.invalid("POST", changesPath, m{"key": "match_price_tolerance_pct", "value": "0.50", "reason": "x"}, "value")

	d := post(it, changesPath, body, 201)
	d.check(t, "PENDING_APPROVAL", "4.1(9) 1:ธีรพงศ์ วัฒนกิจ")
	it.fails("POST", changesPath, with(body, m{"value": 10}), 409, "CHANGE_PENDING")
	value := func() string {
		return e.scalar(`SELECT value::text FROM core.system_control_parameters WHERE key = 'anti_split_window_days'`)
	}
	equal(t, "value before approval", value(), "7")
	equal(t, "status", boss.approve(changesPath+"/"+d.ID, "APPROVED").Status, "APPROVED")
	equal(t, "value after approval", value(), "14")

	d = post(it, changesPath, m{"key": "match_price_tolerance_max", "value": "250.50", "reason": "x"}, 201)
	equal(t, "returned", boss.approve(changesPath+"/"+d.ID, "RETURNED").Status, "RETURNED")
	equal(t, "returned keeps value", e.scalar(`SELECT value::text FROM core.system_control_parameters WHERE key = 'match_price_tolerance_max'`), "100")
	post(it, changesPath, m{"key": "match_price_tolerance_max", "value": "250.50", "reason": "x"}, 201)
}

func TestToaVersionChangesRouting(t *testing.T) {
	e := setup(t)
	it, boss := e.login(admin, true), e.login(md, true)
	waiting := e.login(siteEng, false).submitPR(tiles, 100) // 20,000 บาท ใช้ 1A เดิม

	var d toaDoc
	it.do("POST", toaPath, nil, 201, &d)
	it.fails("POST", toaPath, nil, 409, "DRAFT_EXISTS")
	path := toaPath + "/" + d.ID
	it.do("PUT", path, d.body("ทดสอบ"), 200, &d) // ตารางตาม SRS ต้องผ่านการตรวจทุกข้อ
	equal(t, "nothing changed", len(d.Changed), 0)
	it.fails("POST", path+"/submit", m{"version": d.Version}, 422, "NO_CHANGE")

	bad := func(docType, variant, field string, change func(*toaGroup)) {
		t.Helper()
		var c toaDoc
		it.do("GET", path, nil, 200, &c)
		i, g := c.group(t, docType, variant)
		change(g)
		it.invalid("PUT", path, c.body("x"), "groups."+strconv.Itoa(i)+field)
	}
	role := func(code string) func(*toaGroup) {
		return func(g *toaGroup) { g.Bands[0].Steps[0][0].Role = code }
	}
	bad("VENDOR", "ANY", ".0", role("MD"))
	bad("WRITE_OFF", "HQ", ".0", role("WAREHOUSE_MANAGER"))
	bad("PO", "SITE", ".0", role("SENIOR_BUYER"))
	bad("PO", "HQ", ".0", role("PM"))
	bad("AP_PAYMENT", "ANY", ".0", role("QS_MANAGER"))
	bad("PO", "SITE", ".1", func(g *toaGroup) { g.Bands[1].UpTo = g.Bands[0].UpTo })
	bad("PO", "SITE", ".0", func(g *toaGroup) { g.Bands[0].Steps = nil })
	bad("BOQ", "ANY", "", func(g *toaGroup) { g.Bands = g.Bands[:0] })

	limit := "10000"
	i, g := d.group(t, "SITE_PR", "IN_BUDGET")
	g.Bands[0].UpTo = &limit
	_, own := d.group(t, "CONTROL_PARAMETER", "ANY")
	own.Bands[0].Steps[0][0].Role = "CFO" // ต้องถูกละเว้น
	it.do("PUT", path, d.body("ลดวงเงิน PM"), 200, &d)
	equal(t, "changed", len(d.Changed), 1)
	equal(t, "changed group", d.Changed[0], "SITE_PR/IN_BUDGET")
	equal(t, "order kept", d.Groups[i].DocType, "SITE_PR")

	var sent toaDoc
	it.do("POST", path+"/submit", m{"version": d.Version}, 200, &sent)
	sent.check(t, "PENDING_APPROVAL", "4.1(9) 1:ธีรพงศ์ วัฒนกิจ")
	it.fails("PUT", path, sent.body("x"), 409, "CHANGED")
	equal(t, "status", boss.approve(path, "APPROVED").Status, "ACTIVE")
	equal(t, "one active", e.scalar(`SELECT string_agg(status, ',' ORDER BY id) FROM core.toa_versions`), "RETIRED,ACTIVE")

	e.login(siteEng, false).do("GET", "/api/v1/purchase-requisitions/"+waiting.ID, nil, 200, &waiting)
	equal(t, "waiting document keeps its route", len(waiting.Route.Slots), 1)
	exec(t, e, `UPDATE procurement.purchase_requisitions SET submitted_at = now() - interval '30 days'`)
	next := e.login(siteEng, false).submitPR(tiles, 100)
	equal(t, "new document uses the new table", next.Route.ToaCode, "1B")

	it.do("POST", toaPath, nil, 201, &d)
	it.do("POST", toaPath+"/"+d.ID+"/cancel", m{"version": d.Version}, 200, &d)
	equal(t, "cancelled", d.Status, "CANCELLED")
}

type person struct {
	ID, Status, Email string
	SSOSubject        *string
	Version           int
	Roles             []struct {
		Code    string
		Primary bool
	}
}

func (c *client) person(id string) (p person) {
	c.env.t.Helper()
	c.do("GET", usersPath+"/"+id, nil, 200, &p)
	return p
}

func (c *client) setRoles(id string, want int, code string, roles ...string) {
	c.env.t.Helper()
	body := m{"roles": roles, "version": c.person(id).Version}
	if code == "" {
		c.do("PUT", usersPath+"/"+id+"/roles", body, want, nil)
		return
	}
	c.fails("PUT", usersPath+"/"+id+"/roles", body, want, code)
}

func TestUsersAndRoles(t *testing.T) {
	e := setup(t)
	it := e.login(admin, true)
	body := m{"employeeId": "E900", "email": "new@example.com", "name": "คนใหม่", "ssoSubject": "sub-900", "holdsBankToken": false}

	e.login(audit1, false).fails("POST", usersPath, body, 403, "FORBIDDEN")
	it.invalid("POST", usersPath, with(body, m{"email": "MD@example.com"}), "email")
	it.invalid("POST", usersPath, with(body, m{"employeeId": "E001"}), "employeeId")
	it.invalid("POST", usersPath, m{"email": "x"}, "name", "email")
	id := post(it, usersPath, body, 201).ID
	it.setRoles(id, 200, "", "PM", "QS_MANAGER")
	p := it.person(id)
	equal(t, "PM never primary, QS has one already", p.Roles[0].Primary || p.Roles[1].Primary, false)
	equal(t, "auditor does not see the SSO account", e.login(audit1, false).person(id).SSOSubject == nil, true)
	e.login(id, true).do("GET", "/api/v1/me", nil, 200, nil)

	it.setRoles(id, 422, "SOD_10", "PM", "SYSTEM_ADMIN")
	it.setRoles(admin, 403, "OWN_ACCESS", "SYSTEM_ADMIN", "PM")
	it.setRoles(cfo, 422, "INVALID_INPUT", "NOPE")
	it.fails("PUT", usersPath+"/"+cfo, m{"employeeId": "E003", "email": "cfo@example.com", "name": "x", "holdsBankToken": true, "version": 1}, 422, "SOD_09")
	it.setRoles(pm, 409, "LEADS_PROJECT")
	it.fails("PUT", usersPath+"/"+id+"/roles", m{"roles": []string{}, "version": 99}, 409, "CHANGED")

	// ผู้อนุมัติที่มีเอกสารค้างและไม่มีผู้แทนถอนไม่ได้
	e.approvedPO(poBodyFor(e))
	it.setRoles(user(12), 409, "PRIMARY_APPROVER") // มี QS Manager อีกคนคือคนใหม่
	it.do("PUT", "/api/v1/settings/approvers/QS_MANAGER", m{"primaryId": id, "alternates": []m{}}, 200, nil)
	it.setRoles(user(12), 200, "")
	equal(t, "new primary", e.scalar(`SELECT user_id::text FROM iam.user_roles WHERE role_code = 'QS_MANAGER' AND is_primary`), id)

	// เปลี่ยนบัญชี SSO ตัด session และแจ้งผู้ตรวจสอบ
	other := e.login(id, true)
	v := it.person(id).Version
	it.do("PUT", usersPath+"/"+id, with(body, m{"ssoSubject": "sub-901", "version": v}), 200, nil)
	other.fails("GET", "/api/v1/me", nil, 401, "UNAUTHENTICATED")
	equal(t, "audit told", e.scalar(`SELECT count(*)::text FROM core.notifications WHERE kind = 'SSO_RELINKED' AND user_id = $1`, audit1), "1")
}

func poBodyFor(e *env) m {
	id, line := e.approvedPR(siteEng, tiles, 100)
	return poBody(id, line, 100, "200")
}

func TestSuspendMovesWaitingDocuments(t *testing.T) {
	e := setup(t)
	it := e.login(admin, true)
	w := e.login(siteEng, false).submitPR(tiles, 100)
	equal(t, "waits for PM", w.Route.Slots[0].Approver, "กิตติ ชัยวงศ์")
	status := func(id, to string, want int) {
		t.Helper()
		it.do("PUT", usersPath+"/"+id+"/status", m{"status": to, "reason": "ตรวจสอบเหตุ", "version": it.person(id).Version}, want, nil)
	}
	session := e.login(pm, false)
	status(pm, "SUSPENDED", 200)
	session.fails("GET", "/api/v1/me", nil, 401, "UNAUTHENTICATED")
	reader := e.login(md, true)
	reader.do("GET", "/api/v1/purchase-requisitions/"+w.ID, nil, 200, &w)
	equal(t, "goes to the next level", w.Route.Slots[0].Approver, "วิชัย เรืองเดช")
	status(pm, "ACTIVE", 200)
	equal(t, "roles kept", len(it.person(pm).Roles), 1)

	// Senior PM หลักถูกระงับโดยไม่มีผู้แทน เอกสารค้างจนกว่าจะตั้งผู้อนุมัติหลักใหม่
	exec(t, e, `DELETE FROM iam.approver_alternates`)
	status(seniorPM, "SUSPENDED", 200)
	var roles []struct {
		RoleCode string
		Stuck    []string
	}
	stuck := func() (out []string) {
		it.do("GET", "/api/v1/settings/approvers", nil, 200, &roles)
		for _, r := range roles {
			out = append(out, r.Stuck...)
		}
		return out
	}
	equal(t, "stuck", len(stuck()), 1)
	it.invalid("PUT", "/api/v1/settings/approvers/SENIOR_PM", m{"primaryId": seniorPM, "alternates": []m{}}, "primaryId")
	it.invalid("PUT", "/api/v1/settings/approvers/SENIOR_PM", m{"primaryId": seniorPM2, "alternates": []m{{"userId": seniorPM2, "alternateIds": []string{seniorPM2}}}}, "alternates.0")
	exec(t, e, `UPDATE core.approval_slots SET role_code = 'SENIOR_PM' WHERE status = 'WAITING' AND assigned_to = $1`, seniorPM)
	it.do("PUT", "/api/v1/settings/approvers/SENIOR_PM", m{"primaryId": seniorPM2, "alternates": []m{}}, 200, nil)
	equal(t, "nothing stuck", len(stuck()), 0)

	// พนักงานที่กลับมาทำงานต้องตั้งบทบาทใหม่
	exec(t, e, `UPDATE iam.users SET status = 'TERMINATED', terminated_at = now() WHERE id = $1`, siteEng)
	it.setRoles(siteEng, 422, "USER_TERMINATED", "FOREMAN")
	status(siteEng, "ACTIVE", 200)
	equal(t, "roles cleared", len(it.person(siteEng).Roles), 0)
}

func TestDelegation(t *testing.T) {
	e := setup(t)
	exec(t, e, `INSERT INTO iam.users (id, email, display_name) VALUES ('10000000-0000-0000-0000-000000000090', 'pm3@example.com', 'PM สาม')`)
	exec(t, e, `INSERT INTO iam.user_roles (user_id, role_code) VALUES ('10000000-0000-0000-0000-000000000090', 'PM')`)
	const path = "/api/v1/delegations"
	from, to := e.login(pm, false), e.login(pmB, false)
	body := m{"roleCode": "PM", "toUserId": pmB, "validFrom": day0, "validUntil": day0, "reason": "ลาพักร้อน"}

	e.login(siteEng, false).fails("POST", path, body, 403, "FORBIDDEN")
	e.login(admin, true).fails("POST", path, body, 403, "FORBIDDEN")
	from.fails("POST", path, with(body, m{"toUserId": costMgr}), 422, "DELEGATION_LINE")
	from.fails("POST", path, with(body, m{"toUserId": whsMgr}), 422, "DELEGATION_LINE")
	from.invalid("POST", path, with(body, m{"roleCode": "MD", "validFrom": day(-1), "reason": ""}), "roleCode", "validFrom", "reason")
	from.invalid("POST", path, with(body, m{"validUntil": day(-1)}), "validUntil")
	e.login(seniorPM, false).fails("POST", path, with(body, m{"roleCode": "SENIOR_PM", "toUserId": seniorPM2}), 403, "MFA_REQUIRED")
	var options []struct {
		RoleCode  string
		Delegates []struct{ Name string }
	}
	from.do("GET", path+"/options", nil, 200, &options)
	equal(t, "delegates: PM x2, Senior PM x2", len(options[0].Delegates), 4)

	id := post(from, path, body, 201).ID
	to.fails("POST", path, with(body, m{"toUserId": user(90)}), 422, "SUB_DELEGATION")
	w := e.login(siteEng, false).submitPR(tiles, 100)
	equal(t, "delegate approves", to.decide(w, "APPROVED", ""), "APPROVED")

	var list []struct {
		ID, Status string
		Used       int
		CanRevoke  bool
	}
	to.do("GET", path, nil, 200, &list)
	equal(t, "used and not revocable by delegate", list[0].Used == 1 && !list[0].CanRevoke && list[0].Status == "ACTIVE", true)
	to.fails("POST", path+"/"+id+"/revoke", nil, 403, "FORBIDDEN")
	e.login(user(90), false).fails("POST", path+"/"+id+"/revoke", nil, 404, "NOT_FOUND")
	e.login(admin, true).do("POST", path+"/"+id+"/revoke", nil, 204, nil)
	w = e.login(siteEng, false).submitPR(concrete, 10)
	to.fails("POST", "/api/v1/approvals/"+w.Route.ID+"/decision", m{"decision": "APPROVED"}, 403, "NOT_YOUR_TURN")

	var inbox struct {
		Unread int
		Items  []struct {
			ID, Kind string
			DocType  *string
		}
	}
	to.do("GET", "/api/v1/notifications", nil, 200, &inbox)
	equal(t, "told twice", inbox.Unread, 2)
	to.do("POST", "/api/v1/notifications/read", m{"ids": []string{inbox.Items[0].ID}}, 204, nil)
	to.do("GET", "/api/v1/notifications", nil, 200, &inbox)
	equal(t, "one read", inbox.Unread, 1)
	from.do("GET", "/api/v1/notifications", nil, 200, &inbox)
	equal(t, "opens the document", inbox.Items[0].DocType != nil, true)
	from.do("POST", "/api/v1/notifications/read", m{"ids": []string{}}, 204, nil)
	from.do("GET", "/api/v1/notifications", nil, 200, &inbox)
	equal(t, "all read", inbox.Unread, 0)
}

func TestAntiSplitByVendorOnly(t *testing.T) {
	e := setup(t)
	equal(t, "default", e.scalar(`SELECT value #>> '{}' FROM core.system_control_parameters WHERE key = 'anti_split_po_match'`), "PROJECT_VENDOR")
	first := e.approvedPO(poBodyFor(e)) // 20,000 บาท
	// ย้ายใบแรกให้ใหญ่และอยู่ต่างโครงการ แล้วเทียบเส้นทางของใบที่สองทั้งสองโหมด
	exec(t, e, `UPDATE procurement.purchase_orders SET project_id = $2, total_amount = 290000 WHERE id = $1`, first.ID, projectB)
	routed := func() string {
		id, line := e.approvedPR(siteEng, tiles, 100)
		c := e.login(buyer, false)
		o := post(c, "/api/v1/purchase-orders", poBody(id, line, 100, "200"), 201)
		return c.submit("/api/v1/purchase-orders/"+o.ID, o.Version).Route.ToaCode
	}
	equal(t, "other project not counted", routed(), "3A")
	exec(t, e, `UPDATE core.system_control_parameters SET value = '"VENDOR"' WHERE key = 'anti_split_po_match'`)
	equal(t, "same vendor counted", routed(), "3B")
}

func TestFirstAdmin(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	if err := seed.FirstAdmin(ctx, e.owner, "ผู้ดูแล", "it@example.com", "sub-it"); err == nil {
		t.Fatal("a second first admin was accepted")
	}
	exec(t, e, `DELETE FROM iam.user_roles WHERE role_code = 'SYSTEM_ADMIN'`)
	must(t, seed.FirstAdmin(ctx, e.owner, "ผู้ดูแล", "it@example.com", "sub-it"))
	id := e.scalar(`SELECT id::text FROM iam.users WHERE oidc_subject = 'sub-it'`)
	var users []json.RawMessage
	e.login(id, true).do("GET", usersPath, nil, 200, &users)
	equal(t, "chain intact", e.scalar(`SELECT coalesce(core.verify_audit_chain()::text, 'ok')`), "ok")
}
