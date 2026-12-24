package app

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	"ecms/backend/internal/approval"
	"ecms/backend/internal/platform/blob"
	"ecms/backend/internal/platform/config"
	"ecms/backend/internal/platform/crypt"
	"ecms/backend/internal/platform/db"
	"ecms/backend/internal/platform/jobs"
	"ecms/backend/internal/seed"
	"ecms/backend/migrations"
)

// การทดสอบนี้ใช้ PostgreSQL จริง ตั้ง TEST_DATABASE_URL เป็น superuser ของเครื่องทดสอบ แต่ละ test ได้ฐานข้อมูลใหม่ของตัวเอง

const (
	projectA = "30000000-0000-0000-0000-000000000001"
	projectB = "30000000-0000-0000-0000-000000000002"
	concrete = "20000000-0000-0000-0000-000000000001"
	rebar    = "20000000-0000-0000-0000-000000000002" // งบคงเหลือ 10,000 บาท
	tiles    = "20000000-0000-0000-0000-000000000003" // งบคงเหลือ 800,000 บาท
	steel    = "40000000-0000-0000-0000-000000000002" // ราคาอ้างอิง 200 บาท
)

// later คือวันที่ในอนาคตสำหรับช่องที่ห้ามเป็นวันที่ผ่านมาแล้ว
var later = time.Now().AddDate(0, 2, 0).Format(time.DateOnly)

func user(n int) string { return fmt.Sprintf("10000000-0000-0000-0000-%012d", n) }

var (
	md, seniorPM, seniorPM2, pm, pmB, costMgr = user(1), user(4), user(5), user(6), user(7), user(8)
	siteEng, siteStore, buyer, admin          = user(14), user(15), user(13), user(17)
)

type env struct {
	t       *testing.T
	owner   *sql.DB
	db      *db.DB
	url     string
	storage blob.Config
}

const (
	templateDB = "ecms_test_template"
	testLogin  = "ecms_test_login"
)

var (
	testServer *url.URL
	testKeys   = crypt.NewTestKeyring() // ใช้ร่วมกันทุก test เพราะอัตราค่าจ้างในฐานต้นแบบเข้ารหัสไว้แล้ว
)

// TestMain สร้างฐานข้อมูลต้นแบบครั้งเดียว แล้วแต่ละ test คัดลอกไปใช้
func TestMain(m *testing.M) {
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		fmt.Println("skipping database tests: TEST_DATABASE_URL is not set")
		os.Exit(0)
	}
	if err := prepareTemplate(base); err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func databaseURL(name string, login *url.Userinfo) string {
	u := *testServer
	u.Path = "/" + name
	if login != nil {
		u.User = login
	}
	return u.String()
}

func prepareTemplate(base string) error {
	var err error
	if testServer, err = url.Parse(base); err != nil {
		return err
	}
	server, err := sql.Open("pgx", base)
	if err != nil {
		return err
	}
	defer server.Close()
	for _, q := range []string{
		"DROP DATABASE IF EXISTS " + templateDB + " WITH (FORCE)",
		"CREATE DATABASE " + templateDB,
	} {
		if _, err := server.Exec(q); err != nil {
			return err
		}
	}
	owner, err := sql.Open("pgx", databaseURL(templateDB, nil))
	if err != nil {
		return err
	}
	defer owner.Close()
	goose.SetBaseFS(migrations.FS)
	goose.SetLogger(goose.NopLogger())
	if err := goose.SetDialect("postgres"); err != nil {
		return err
	}
	ctx := context.Background()
	if err := goose.UpContext(ctx, owner, "."); err != nil {
		return err
	}
	if err := seed.Dev(ctx, owner); err != nil {
		return err
	}
	if err := seed.Wages(ctx, owner, testKeys); err != nil {
		return err
	}
	_, err = owner.Exec("DO $$ BEGIN CREATE ROLE " + testLogin + " LOGIN PASSWORD 'test' IN ROLE ecms_app; EXCEPTION WHEN duplicate_object THEN NULL; END $$")
	return err
}

func setup(t *testing.T) *env {
	t.Helper()
	return setupWith(t, config.External{})
}

// setupWith ใช้ทดสอบระบบภายนอกที่จำลองด้วย httptest
func setupWith(t *testing.T, external config.External) *env {
	t.Helper()
	t.Parallel()
	server, err := sql.Open("pgx", databaseURL("postgres", nil))
	must(t, err)
	name := "ecms_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	_, err = server.Exec("CREATE DATABASE " + name + " TEMPLATE " + templateDB)
	must(t, err)
	owner, err := sql.Open("pgx", databaseURL(name, nil))
	must(t, err)
	t.Cleanup(func() {
		owner.Close()
		if _, err := server.Exec("DROP DATABASE " + name + " WITH (FORCE)"); err != nil {
			t.Log(err)
		}
		server.Close()
	})

	d, err := db.Open(context.Background(), databaseURL(name, url.UserPassword(testLogin, "test")))
	must(t, err)
	t.Cleanup(d.Pool.Close)
	storage := blob.Config{Dir: t.TempDir()}
	h, err := New(context.Background(), config.Config{Env: config.Development, DevLogin: true, DataKeys: testKeys, Storage: storage, External: external}, d)
	must(t, err)
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &env{t: t, owner: owner, db: d, url: srv.URL, storage: storage}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type client struct {
	env  *env
	http *http.Client
}

func (e *env) login(userID string, mfa bool) *client {
	e.t.Helper()
	jar, _ := cookiejar.New(nil)
	c := &client{env: e, http: &http.Client{Jar: jar}}
	c.do("POST", "/api/v1/auth/dev-login", map[string]any{"userId": userID, "mfa": mfa}, 204, nil)
	return c
}

func (c *client) send(method, path string, body any, header http.Header) (int, []byte) {
	c.env.t.Helper()
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		must(c.env.t, err)
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, c.env.url+path, r)
	must(c.env.t, err)
	for k, v := range header {
		req.Header[k] = v
	}
	res, err := c.http.Do(req)
	must(c.env.t, err)
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	must(c.env.t, err)
	return res.StatusCode, b
}

func (c *client) do(method, path string, body any, want int, out any) {
	c.env.t.Helper()
	status, b := c.send(method, path, body, http.Header{"Idempotency-Key": {uuid.NewString()}})
	if status != want {
		c.env.t.Fatalf("%s %s = %d %s, want %d", method, path, status, b, want)
	}
	if out != nil {
		must(c.env.t, json.Unmarshal(b, out))
	}
}

func (c *client) fails(method, path string, body any, want int, code string) {
	c.env.t.Helper()
	var e struct{ Code string }
	c.do(method, path, body, want, &e)
	if e.Code != code {
		c.env.t.Fatalf("%s %s code = %s, want %s", method, path, e.Code, code)
	}
}

type pr struct {
	ID, DocNo, Status string
	Version           int
	Total             *string
	OverBudget        bool
	SplitFlagged      bool
	CanEdit           bool
	Lines             []struct{ UnitPrice, Amount *string }
	Route             *struct {
		ID, ToaCode, Status string
		CurrentStep, Round  int
		CanDecide           bool
		Slots               []struct {
			Step                          int
			Approver, RouteReason, Status string
		}
	}
}

func prBody(project, wbs string, qty int) map[string]any {
	return map[string]any{"projectId": project, "wbsId": wbs, "neededBy": later, "purpose": "ทดสอบ",
		"lines": []map[string]any{{"itemId": steel, "qty": fmt.Sprint(qty)}}}
}

func (c *client) submitPR(wbs string, qty int) pr {
	c.env.t.Helper()
	var p pr
	c.do("POST", "/api/v1/purchase-requisitions", prBody(projectA, wbs, qty), 201, &p)
	c.do("POST", "/api/v1/purchase-requisitions/"+p.ID+"/submit", map[string]any{"version": p.Version}, 200, &p)
	return p
}

func (c *client) decide(p pr, decision, comment string) string {
	c.env.t.Helper()
	var out struct{ Status string }
	c.do("POST", "/api/v1/approvals/"+p.Route.ID+"/decision", map[string]any{"decision": decision, "comment": comment}, 200, &out)
	return out.Status
}

func (p pr) check(t *testing.T, toa string, approvers ...string) {
	t.Helper()
	var got []string
	for _, s := range p.Route.Slots {
		got = append(got, fmt.Sprintf("%d:%s", s.Step, s.Approver))
	}
	if p.Route.ToaCode != toa || strings.Join(got, " ") != strings.Join(approvers, " ") {
		t.Fatalf("route = TOA %s %v, want TOA %s %v", p.Route.ToaCode, got, toa, approvers)
	}
}

func TestRequisitionApprovedWithinBudget(t *testing.T) {
	e := setup(t)
	eng := e.login(siteEng, false)
	p := eng.submitPR(tiles, 500) // 100,000 บาท
	p.check(t, "1B", "1:กิตติ ชัยวงศ์", "2:วิชัย เรืองเดช")
	if p.Total != nil || p.Lines[0].UnitPrice != nil {
		t.Error("site engineer must not see prices (SRS 2.2)")
	}

	senior := e.login(seniorPM, true)
	senior.fails("POST", "/api/v1/approvals/"+p.Route.ID+"/decision", map[string]any{"decision": "APPROVED"}, 403, "NOT_YOUR_TURN")
	eng.fails("POST", "/api/v1/approvals/"+p.Route.ID+"/decision", map[string]any{"decision": "APPROVED"}, 403, "NOT_YOUR_TURN")

	if s := e.login(pm, false).decide(p, "APPROVED", ""); s != "PENDING" {
		t.Fatalf("status after PM = %s", s)
	}
	e.login(seniorPM, false).fails("POST", "/api/v1/approvals/"+p.Route.ID+"/decision", map[string]any{"decision": "APPROVED"}, 403, "MFA_REQUIRED")
	if s := senior.decide(p, "APPROVED", ""); s != "APPROVED" {
		t.Fatalf("status after Senior PM = %s", s)
	}
	senior.fails("POST", "/api/v1/approvals/"+p.Route.ID+"/decision", map[string]any{"decision": "APPROVED"}, 409, "CHANGED")

	var got pr
	senior.do("GET", "/api/v1/purchase-requisitions/"+p.ID, nil, 200, &got)
	if got.Status != "APPROVED" || got.Total == nil || *got.Total != "100000" {
		t.Errorf("got %+v", got)
	}
}

// TC-PRC-008
func TestOverBudgetRoutesTo2A(t *testing.T) {
	e := setup(t)
	p := e.login(siteEng, false).submitPR(rebar, 200) // 40,000 บาท งบเหลือ 10,000
	if !p.OverBudget {
		t.Error("must be tagged over budget")
	}
	p.check(t, "2A", "1:กิตติ ชัยวงศ์", "2:สุรชัย มั่นคง", "2:วิชัย เรืองเดช")

	e.login(pm, false).decide(p, "APPROVED", "")
	if s := e.login(costMgr, true).decide(p, "APPROVED", ""); s != "PENDING" {
		t.Fatalf("parallel step finished after one approval: %s", s)
	}
	if s := e.login(seniorPM, true).decide(p, "APPROVED", ""); s != "APPROVED" {
		t.Fatalf("status = %s", s)
	}
}

// TC-CTL-030: 40,000 สองใบใน WBS เดียวกัน แม้ส่งพร้อมกัน ใบที่ถึงทีหลังต้องยกระดับ
func TestAntiSplitting(t *testing.T) {
	e := setup(t)
	eng := e.login(siteEng, false)
	drafts := make([]pr, 2)
	for i := range drafts {
		eng.do("POST", "/api/v1/purchase-requisitions", prBody(projectA, tiles, 200), 201, &drafts[i])
	}
	results := make([][]byte, 2)
	var wg sync.WaitGroup
	for i, p := range drafts {
		wg.Go(func() {
			_, results[i] = eng.send("POST", "/api/v1/purchase-requisitions/"+p.ID+"/submit", map[string]any{"version": p.Version}, nil)
		})
	}
	wg.Wait()
	codes := map[string]bool{}
	for _, b := range results {
		var p pr
		must(t, json.Unmarshal(b, &p))
		if p.Route == nil {
			t.Fatalf("submit failed: %s", b)
		}
		codes[fmt.Sprintf("%s split=%v", p.Route.ToaCode, p.SplitFlagged)] = true
	}
	if !codes["1A split=false"] || !codes["1B split=true"] {
		t.Fatalf("routes = %v", codes)
	}
	var n int
	must(t, e.owner.QueryRow(`SELECT count(*) FROM core.control_exceptions WHERE exception_type = 'ANTI_SPLIT'`).Scan(&n))
	if n != 1 {
		t.Errorf("exceptions = %d, want 1", n)
	}
}

func TestReturnEditResubmit(t *testing.T) {
	e := setup(t)
	eng, manager := e.login(siteEng, false), e.login(pm, false)
	p := eng.submitPR(tiles, 10)
	manager.fails("POST", "/api/v1/approvals/"+p.Route.ID+"/decision", map[string]any{"decision": "RETURNED"}, 422, "INVALID_INPUT")
	manager.decide(p, "RETURNED", "ขอเพิ่มจำนวน")

	eng.do("GET", "/api/v1/purchase-requisitions/"+p.ID, nil, 200, &p)
	if p.Status != "RETURNED" || !p.CanEdit {
		t.Fatalf("got %+v", p)
	}
	stale := prBody(projectA, tiles, 400)
	stale["version"] = p.Version - 1
	eng.fails("PUT", "/api/v1/purchase-requisitions/"+p.ID, stale, 409, "CHANGED")
	stale["version"] = p.Version
	eng.do("PUT", "/api/v1/purchase-requisitions/"+p.ID, stale, 200, &p)
	eng.do("POST", "/api/v1/purchase-requisitions/"+p.ID+"/submit", map[string]any{"version": p.Version}, 200, &p)
	if p.Route.Round != 2 || p.Route.ToaCode != "1B" {
		t.Errorf("round %d TOA %s, want round 2 TOA 1B", p.Route.Round, p.Route.ToaCode)
	}
}

func TestProjectScope(t *testing.T) {
	e := setup(t)
	eng := e.login(siteEng, false)
	p := eng.submitPR(tiles, 10)

	eng.fails("POST", "/api/v1/purchase-requisitions", prBody(projectB, concrete, 1), 403, "FORBIDDEN")
	other := e.login(pmB, false)
	other.fails("GET", "/api/v1/purchase-requisitions/"+p.ID, nil, 404, "NOT_FOUND")
	var projects []struct{ Code string }
	other.do("GET", "/api/v1/projects", nil, 200, &projects)
	if len(projects) != 1 || projects[0].Code != "P-2602" {
		t.Errorf("PM B sees %v", projects)
	}
	eng.fails("GET", "/api/v1/projects/"+projectA+"/budgets", nil, 403, "FORBIDDEN")
	e.login(buyer, false).fails("POST", "/api/v1/purchase-requisitions", prBody(projectA, tiles, 1), 403, "FORBIDDEN")

	// ถ้าลืมตั้งขอบเขต ฐานข้อมูลต้องไม่คืนแถวใด
	var n int
	must(t, e.db.Pool.QueryRow(context.Background(), `SELECT count(*) FROM procurement.purchase_requisitions`).Scan(&n))
	if n != 0 {
		t.Errorf("unscoped query sees %d rows, want 0", n)
	}
}

func TestIdempotentCreate(t *testing.T) {
	e := setup(t)
	eng := e.login(siteEng, false)
	key := http.Header{"Idempotency-Key": {"same-key"}}
	var a, b pr
	_, body := eng.send("POST", "/api/v1/purchase-requisitions", prBody(projectA, tiles, 1), key)
	must(t, json.Unmarshal(body, &a))
	_, body = eng.send("POST", "/api/v1/purchase-requisitions", prBody(projectA, tiles, 1), key)
	must(t, json.Unmarshal(body, &b))
	if a.ID == "" || a.ID != b.ID {
		t.Errorf("retry created another document: %s %s", a.ID, b.ID)
	}
	if status, _ := eng.send("POST", "/api/v1/purchase-requisitions", prBody(projectA, tiles, 2), key); status != 409 {
		t.Errorf("same key with another body = %d, want 409", status)
	}
}

func TestSessionEndsWhenUserIsTerminated(t *testing.T) {
	e := setup(t)
	eng := e.login(siteEng, false)
	eng.do("GET", "/api/v1/me", nil, 200, nil)
	exec(t, e, `UPDATE iam.users SET status = 'TERMINATED' WHERE id = $1`, siteEng)
	eng.fails("GET", "/api/v1/me", nil, 401, "UNAUTHENTICATED")

	store := e.login(siteStore, false)
	exec(t, e, `UPDATE iam.sessions SET last_seen_at = now() - interval '16 minutes' WHERE user_id = $1`, siteStore)
	store.fails("GET", "/api/v1/me", nil, 401, "UNAUTHENTICATED")
}

func TestCrossOriginPostIsBlocked(t *testing.T) {
	e := setup(t)
	status, _ := e.login(siteEng, false).send("POST", "/api/v1/auth/logout", nil, http.Header{"Sec-Fetch-Site": {"cross-site"}})
	if status != 403 {
		t.Errorf("status = %d, want 403", status)
	}
}

func TestDelegateDecides(t *testing.T) {
	e := setup(t)
	p := e.login(siteEng, false).submitPR(tiles, 10)
	exec(t, e, `INSERT INTO iam.delegations (role_code, from_user, to_user, valid_from, valid_until, reason, created_by)
		VALUES ('PM', $1, $2, now() - interval '1 hour', now() + interval '1 day', 'ลาพักร้อน', $1)`, pm, pmB)
	delegate := e.login(pmB, false)
	var inbox []struct {
		DocNo      string
		OnBehalfOf *string
	}
	delegate.do("GET", "/api/v1/approvals", nil, 200, &inbox)
	if len(inbox) != 1 || inbox[0].OnBehalfOf == nil {
		t.Fatalf("inbox = %+v", inbox)
	}
	if s := delegate.decide(p, "APPROVED", ""); s != "APPROVED" {
		t.Errorf("status = %s", s)
	}
}

func TestSLAEscalation(t *testing.T) {
	e := setup(t)
	p := e.login(siteEng, false).submitPR(tiles, 500)
	e.login(pm, false).decide(p, "APPROVED", "")
	exec(t, e, `UPDATE core.approval_slots SET activated_at = now() - interval '25 hours' WHERE status = 'WAITING'`)

	n, err := approval.NewService(e.db).ProcessSLA(context.Background())
	must(t, err)
	if n != 1 {
		t.Fatalf("escalated %d, want 1", n)
	}
	var to, reason string
	must(t, e.owner.QueryRow(`SELECT assigned_to::text, route_reason FROM core.approval_slots WHERE status = 'WAITING'`).Scan(&to, &reason))
	if to != seniorPM2 || reason != "SLA_ESCALATED" {
		t.Errorf("slot = %s %s", to, reason)
	}
	if n, err := approval.NewService(e.db).ProcessSLA(context.Background()); err != nil || n != 0 {
		t.Errorf("second run = %d, %v", n, err)
	}
}

func exec(t *testing.T, e *env, query string, args ...any) {
	t.Helper()
	_, err := e.owner.Exec(query, args...)
	must(t, err)
}

func TestDatabaseControls(t *testing.T) {
	e := setup(t)
	p := e.login(siteEng, false).submitPR(tiles, 10)
	rejected := func(name, constraint, query string, args ...any) {
		t.Helper()
		_, err := e.owner.Exec(query, args...)
		if err == nil {
			t.Errorf("%s: database accepted it", name)
		} else if constraint != "" && !db.Violates(err, constraint) {
			t.Errorf("%s: %v, want constraint %s", name, err, constraint)
		}
	}
	rejected("SOD-00", "sod_00", `UPDATE core.approval_slots SET assigned_to = $1 WHERE request_id = $2`, siteEng, p.Route.ID)
	rejected("SOD-10", "sod_10", `INSERT INTO iam.user_roles (user_id, role_code) VALUES ($1, 'PM')`, admin)
	rejected("มอบอำนาจข้ามสายงาน", "delegation_line", `INSERT INTO iam.delegations (role_code, from_user, to_user, valid_from, valid_until, reason, created_by)
		VALUES ('SENIOR_PM', $1, $2, now(), now() + interval '1 day', 'x', $1)`, seniorPM, costMgr)
	rejected("มอบอำนาจให้ระดับต่ำกว่า", "delegation_line", `INSERT INTO iam.delegations (role_code, from_user, to_user, valid_from, valid_until, reason, created_by)
		VALUES ('SENIOR_PM', $1, $2, now(), now() + interval '1 day', 'x', $1)`, seniorPM, pm)
	exec(t, e, `INSERT INTO iam.delegations (role_code, from_user, to_user, valid_from, valid_until, reason, created_by)
		VALUES ('PM', $1, $2, now(), now() + interval '1 day', 'x', $1)`, pm, pmB)
	rejected("มอบอำนาจต่อเป็นทอด", "delegation_chain", `INSERT INTO iam.delegations (role_code, from_user, to_user, valid_from, valid_until, reason, created_by)
		VALUES ('PM', $1, $2, now(), now() + interval '1 day', 'x', $1)`, pmB, seniorPM)
	rejected("ช่วงวงเงิน TOA ซ้อนกัน", "", `INSERT INTO core.toa_rules (version_id, code, doc_type, variant, amount_over, amount_up_to, mode, description)
		VALUES (1, 'X', 'SITE_PR', 'IN_BUDGET', 40000, 60000, 'SEQUENTIAL', 'x')`)
	rejected("สต็อกติดลบ", "", `INSERT INTO inventory.stock_balances (warehouse_id, item_id, on_hand) VALUES (gen_random_uuid(), $1, -1)`, steel)

	var contract string
	must(t, e.owner.QueryRow(`INSERT INTO project.client_contracts (project_id, contract_no, original_value, delivery_date, created_by)
		VALUES ($1, 'C-1', 1000000, '2027-08-31', $2) RETURNING id`, projectA, seniorPM).Scan(&contract))
	exec(t, e, `INSERT INTO project.payment_milestones (contract_id, seq, description, pct) VALUES ($1, 1, 'งวดที่ 1', 60)`, contract)
	rejected("milestone ไม่ครบ 100%", "milestones_total", `UPDATE project.client_contracts SET status = 'PENDING_APPROVAL' WHERE id = $1`, contract)
	exec(t, e, `INSERT INTO project.payment_milestones (contract_id, seq, description, pct) VALUES ($1, 2, 'งวดที่ 2', 40)`, contract)
	exec(t, e, `UPDATE project.client_contracts SET status = 'APPROVED_LOCKED' WHERE id = $1`, contract)
	rejected("แก้มูลค่าสัญญาหลังล็อก", "contract_locked", `UPDATE project.client_contracts SET original_value = 2 WHERE id = $1`, contract)
}

func TestAuditChainDetectsTampering(t *testing.T) {
	e := setup(t)
	e.login(siteEng, false).submitPR(tiles, 10)
	verify := func() *int64 {
		var seq *int64
		must(t, e.owner.QueryRow(`SELECT core.verify_audit_chain()`).Scan(&seq))
		return seq
	}
	if seq := verify(); seq != nil {
		t.Fatalf("clean chain reported broken at %d", *seq)
	}
	if _, err := e.owner.Exec(`UPDATE core.audit_log SET action = 'X' WHERE seq = 2`); err == nil {
		t.Fatal("audit log accepted an update")
	}
	exec(t, e, `ALTER TABLE core.audit_log DISABLE TRIGGER append_only`)
	exec(t, e, `UPDATE core.audit_log SET action = 'X' WHERE seq = 2`)
	if seq := verify(); seq == nil || *seq != 2 {
		t.Errorf("tampering not found, got %v", seq)
	}
}

func TestJobRetryThenDead(t *testing.T) {
	e := setup(t)
	ctx := context.Background()
	w := jobs.NewWorker(e.db)
	w.RetryAfter = 0
	calls := 0
	w.Handle("boom", func(context.Context, []byte) error { calls++; panic("boom") })
	for range 2 {
		must(t, e.db.InTx(ctx, db.SystemScope, func(tx pgx.Tx) error { return jobs.Enqueue(ctx, tx, "boom", "once", nil) }))
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		found, err := w.RunOne(ctx)
		must(t, err)
		if !found {
			break
		}
	}
	var status string
	must(t, e.owner.QueryRow(`SELECT status FROM core.jobs`).Scan(&status))
	if calls != 5 || status != "DEAD" {
		t.Errorf("calls = %d, status = %s; want 5 and DEAD", calls, status)
	}
}

func TestMigrationsRollBack(t *testing.T) {
	e := setup(t)
	must(t, goose.DownToContext(context.Background(), e.owner, ".", 0))
	must(t, goose.UpContext(context.Background(), e.owner, "."))
}
