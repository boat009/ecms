package app

import (
	"bufio"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"ecms/backend/internal/oversight"
	"ecms/backend/internal/platform/blob"
)

type auditPage struct {
	Entries []struct {
		Seq                                       int64
		Actor, Action, EntityType, EntityID, Hash string
		DocNo                                     *string
		Detail                                    m
	}
	Names map[string]string
	Next  *int64
}

type auditState struct {
	Entries, CopiedTo int64
	Problem           *string
	BrokenSeq         *int64
	CheckedAt         *string
	Checking          bool
}

func (c *client) auditLog(query string) (p auditPage) {
	c.env.t.Helper()
	c.do("GET", "/api/v1/audit-log?"+query, nil, 200, &p)
	return p
}

func TestAuditLogScreen(t *testing.T) {
	e := setup(t)
	eng := e.login(siteEng, false)
	p := eng.submitPR(tiles, 10)
	eng.fails("POST", "/api/v1/approvals/"+p.Route.ID+"/decision", m{"decision": "APPROVED"}, 403, "NOT_YOUR_TURN")
	eng.fails("GET", "/api/v1/audit-log", nil, 403, "FORBIDDEN")

	audit := e.login(auditor, false)
	found := audit.auditLog("q=" + p.DocNo)
	equal(t, "entries of the document", len(found.Entries), 2)
	equal(t, "newest first", found.Entries[0].Action, "SUBMIT")
	equal(t, "document number", *found.Entries[1].DocNo, p.DocNo)

	denied := audit.auditLog("action=DENIED")
	equal(t, "refused decision is recorded, refused view is not", len(denied.Entries), 1)
	equal(t, "reason", fmt.Sprint(denied.Entries[0].Detail["code"]), "NOT_YOUR_TURN")
	equal(t, "wildcards are literal", len(audit.auditLog("q=%25").Entries), 0)
	equal(t, "nothing before 2000", len(audit.auditLog("to=2000-01-01").Entries), 0)
	audit.invalid("GET", "/api/v1/audit-log?from=1/1/2026", nil, "from")

	exec(t, e, `INSERT INTO core.audit_log (actor_id, action, entity_type, entity_id, detail) SELECT $1::uuid, 'TEST', 'PAGE', n::text, jsonb_build_object('to', $1::uuid) FROM generate_series(1, 60) n`, pm)
	first := audit.auditLog("entityType=PAGE")
	equal(t, "page size", len(first.Entries), 50)
	equal(t, "names of ids in the detail", first.Names[pm], first.Entries[0].Actor)
	rest := audit.auditLog(fmt.Sprintf("entityType=PAGE&before=%d", *first.Next))
	equal(t, "last page", len(rest.Entries), 10)
	if rest.Next != nil {
		t.Error("last page must not have a next page")
	}

	system := e.login(admin, true)
	equal(t, "System Admin does not see business documents", len(system.auditLog("q="+p.DocNo).Entries), 0)
	if len(system.auditLog("entityType=USER").Entries) == 0 {
		t.Error("System Admin must see sign-ins")
	}
}

func (e *env) auditCheck(a blob.Archive) error {
	return oversight.NewService(e.db).CheckAudit(context.Background(), a)
}

func (e *env) alerts() string {
	return e.scalar(`SELECT count(*)::text FROM core.notifications WHERE user_id = '` + auditor + `' AND kind = 'AUDIT_LOG'`)
}

func (c *client) auditState(t *testing.T, problem string, seq int64) (s auditState) {
	t.Helper()
	c.do("GET", "/api/v1/audit-log/status", nil, 200, &s)
	got, at := "", int64(0)
	if s.Problem != nil {
		got = *s.Problem
	}
	if s.BrokenSeq != nil {
		at = *s.BrokenSeq
	}
	equal(t, "problem", got, problem)
	equal(t, "first broken entry", at, seq)
	return s
}

func TestAuditCopyAndAlert(t *testing.T) {
	e := setup(t)
	folder := t.TempDir()
	copies, err := blob.OpenArchive(blob.Config{Dir: folder}, 10)
	must(t, err)
	audit := e.login(auditor, false)
	if s := audit.auditState(t, "", 0); s.CheckedAt != nil {
		t.Error("nothing has been checked yet")
	}
	audit.do("POST", "/api/v1/audit-log/verify", nil, 202, nil)
	audit.do("POST", "/api/v1/audit-log/verify", nil, 202, nil)
	equal(t, "one job for repeated clicks", e.scalar(`SELECT count(*)::text FROM core.jobs WHERE kind = 'audit.verify'`), "1")

	e.login(siteEng, false).submitPR(tiles, 10)
	must(t, e.auditCheck(copies))
	s := audit.auditState(t, "", 0)
	equal(t, "everything is copied", s.CopiedTo, s.Entries)

	// สำเนาต้องตรวจ hash ซ้ำได้โดยไม่ใช้ฐานข้อมูล
	files, err := filepath.Glob(folder + "/audit-log/*")
	must(t, err)
	equal(t, "files", len(files), 1)
	f, err := os.Open(files[0])
	must(t, err)
	defer f.Close()
	unzip, err := gzip.NewReader(f)
	must(t, err)
	previous, lines := "", int64(0)
	for scan := bufio.NewScanner(unzip); scan.Scan(); lines++ {
		var line struct{ Payload, PrevHash, Hash string }
		must(t, json.Unmarshal(scan.Bytes(), &line))
		raw, err := hex.DecodeString(line.PrevHash)
		must(t, err)
		sum := sha256.Sum256(append(raw, line.Payload...))
		if line.PrevHash != previous || hex.EncodeToString(sum[:]) != line.Hash {
			t.Fatalf("line %d of the copy does not verify", lines+1)
		}
		previous = line.Hash
	}
	equal(t, "lines", lines, s.Entries)

	must(t, e.auditCheck(copies)) // ไม่มีรายการใหม่ ไม่ต้องส่งไฟล์
	e.login(pm, false)
	must(t, e.auditCheck(copies))
	files, _ = filepath.Glob(folder + "/audit-log/*")
	equal(t, "only new entries are added", len(files), 2)
	equal(t, "no alert while intact", e.alerts(), "0")

	// ที่เก็บสำเนาล่ม: เตือนครั้งเดียว คิวลองใหม่ และไม่เสียค่าที่ส่งสำเร็จล่าสุด
	e.login(pm, false)
	for range 2 {
		if err := e.auditCheck(brokenStore{copies}); err == nil {
			t.Fatal("a failed copy must be retried")
		}
	}
	before := audit.auditState(t, "COPY_FAILED", 0)
	equal(t, "one alert for one outage", e.alerts(), "1")
	must(t, e.auditCheck(copies))
	if after := audit.auditState(t, "", 0); after.CopiedTo <= before.CopiedTo || before.CopiedTo == 0 {
		t.Errorf("copied to %d, then %d", before.CopiedTo, after.CopiedTo)
	}

	exec(t, e, `ALTER TABLE core.audit_log DISABLE TRIGGER append_only`)
	exec(t, e, `UPDATE core.audit_log SET action = 'X' WHERE seq = 2`)
	must(t, e.auditCheck(copies))
	must(t, e.auditCheck(copies))
	audit.auditState(t, "CHAIN_BROKEN", 2)
	equal(t, "one alert for one break", e.alerts(), "2")
	equal(t, "MD is told too", e.scalar(`SELECT count(*)::text FROM core.notifications WHERE user_id = '`+md+`' AND kind = 'AUDIT_LOG'`), "1")

	// ผู้คุมฐานข้อมูลคำนวณ chain ใหม่ทั้งเส้น Hash Chain เพียงอย่างเดียวจับไม่ได้ แต่สำเนาจับได้
	exec(t, e, `DO $$ DECLARE r core.audit_log; h bytea := '\x'; BEGIN
	  FOR r IN SELECT * FROM core.audit_log ORDER BY seq LOOP
	    r.prev_hash := h; h := core.audit_hash(r); UPDATE core.audit_log SET prev_hash = r.prev_hash, hash = h WHERE seq = r.seq;
	  END LOOP; END $$`)
	equal(t, "chain alone looks intact", e.scalar(`SELECT coalesce(core.verify_audit_chain()::text, 'ok')`), "ok")
	must(t, e.auditCheck(copies))
	audit.auditState(t, "COPY_MISMATCH", 2)
	equal(t, "alert for the rewrite", e.alerts(), "3")
	must(t, e.auditCheck(copies))
	equal(t, "current rows are archived beside the originals once", audit.auditState(t, "COPY_MISMATCH", 2).CopiedTo > 0, true)
	files, _ = filepath.Glob(folder + "/audit-log/*")
	equal(t, "files after the rewrite", len(files), 4)
}

func TestAuditTailDeletion(t *testing.T) {
	e := setup(t)
	copies, err := blob.OpenArchive(blob.Config{Dir: t.TempDir()}, 10)
	must(t, err)
	audit := e.login(auditor, false)
	must(t, e.auditCheck(copies))
	last := audit.auditState(t, "", 0).Entries
	exec(t, e, `ALTER TABLE core.audit_log DISABLE TRIGGER append_only`)
	exec(t, e, `DELETE FROM core.audit_log WHERE seq = $1`, last)
	must(t, e.auditCheck(copies))
	audit.auditState(t, "COPY_MISMATCH", last)
}

type brokenStore struct{ blob.Archive }

func (brokenStore) Put(context.Context, string, []byte) error { return errors.New("storage is down") }

func TestSoDCounts(t *testing.T) {
	e := setup(t)
	exec(t, e, `INSERT INTO core.audit_log (actor_id, action, entity_type, entity_id, detail) VALUES ($1, 'DENIED', 'REQUEST', '/x', '{"code":"SOD_03"}'), ($1, 'DENIED', 'REQUEST', '/x', '{"code":"FORBIDDEN"}')`, buyer)
	exec(t, e, `INSERT INTO core.control_exceptions (exception_type, doc_type, doc_id, reviewer_role, detail, raised_by) VALUES ('SUBSTITUTE_RECEIVER', 'GR', gen_random_uuid(), 'CFO', '{}', $1)`, buyer)
	var got []struct {
		Rule               string
		Denied, Exceptions int
	}
	e.login(accMgr, true).do("GET", "/api/v1/sod-counts", nil, 200, &got)
	equal(t, "counts", fmt.Sprint(got), "[{SOD-02 0 1} {SOD-03 1 0}]")
	e.login(buyer, false).fails("GET", "/api/v1/sod-counts", nil, 403, "FORBIDDEN")
}

func TestPhotoRetention(t *testing.T) {
	e := setup(t)
	files, err := blob.Open(e.storage)
	must(t, err)
	ctx := context.Background()
	project := projectA
	inspection := func(no string) string {
		return e.scalar(`INSERT INTO site.inspection_requests (doc_no, project_id, purpose, wbs_id, description, created_by) VALUES ($1, $2, 'MATERIAL_SPEC', $3, 'ทดสอบ', $4) RETURNING id::text`, no, project, tiles, siteEng)
	}
	ipcInspection, plain := inspection("IR-T1"), inspection("IR-T2")
	exec(t, e, `ALTER TABLE subcon.ipcs DISABLE TRIGGER ALL`) // ไม่ต้องสร้างสัญญาจริง
	exec(t, e, `INSERT INTO subcon.ipcs (doc_no, contract_id, project_id, period_no, inspection_id, gross_amount, advance_deduct, retention_deduct, vat_amount, wht_amount, net_payable, document_date, status, created_by)
		VALUES ('IPC-T', gen_random_uuid(), $1, 1, $2, 1, 0, 0, 0, 0, 1, current_date, 'CANCELLED', $3)`, project, ipcInspection, siteEng)
	photo := func(kind, owner string, project any, financial bool, years int, retain any) string {
		id := uuid.NewString()
		must(t, files.Put(ctx, "p/"+id, "image/jpeg", []byte("x")))
		exec(t, e, `INSERT INTO core.attachments (id, entity_type, entity_id, project_id, object_key, file_name, content_type, size_bytes, sha256, source, is_financial_evidence, uploaded_by, server_synced_at, retain_until)
			VALUES ($1::uuid, $2, $3, $4, 'p/' || $1::uuid, 'x', 'image/jpeg', 1, '\x00', 'IN_APP_CAMERA', $5, $6, now() - make_interval(years => $7), $8)`, id, kind, owner, project, financial, siteEng, years, retain)
		if kind == "INSPECTION" {
			exec(t, e, `INSERT INTO site.photos (attachment_id, project_id, inspection_id) VALUES ($1, $2, $3)`, id, project, owner)
		}
		return id
	}
	general := photo("INSPECTION", plain, project, false, 6, nil)
	held := photo("INSPECTION", plain, project, false, 6, "2999-01-01")
	evidence := photo("INSPECTION", ipcInspection, project, false, 6, nil)
	oldEvidence := photo("INSPECTION", ipcInspection, project, false, 12, nil)
	receipt := photo("GR", uuid.NewString(), project, true, 9, nil)
	hq := photo("GR", uuid.NewString(), nil, true, 12, nil)

	watch := oversight.NewService(e.db)
	purge := func(what string, want int, left ...string) {
		t.Helper()
		n, err := watch.PurgePhotos(ctx, files)
		must(t, err)
		equal(t, what, n, want)
		for _, id := range left {
			equal(t, what+" keeps "+id, e.scalar(`SELECT count(*)::text FROM core.attachments WHERE id = '`+id+`'`), "1")
		}
	}
	purge("open project", 1, general, held, evidence, oldEvidence, receipt) // เฉพาะหลักฐานของคลัง HQ
	if _, err := files.Open(ctx, "p/"+hq); err == nil {
		t.Error("file of a purged photo still exists")
	}
	exec(t, e, `UPDATE project.projects SET status = 'CLOSED', closed_at = now() - interval '4 years' WHERE id = $1`, project)
	purge("closed 4 years", 1, general, held, evidence, receipt)
	exec(t, e, `UPDATE project.projects SET closed_at = now() - interval '5 years 1 day' WHERE id = $1`, project)
	must(t, files.Delete(ctx, "p/"+general)) // รอบก่อนลบไฟล์แล้วแต่ยังไม่ได้ลบแถว
	purge("closed 5 years", 1, held, evidence, receipt)
	purge("again", 0)
	equal(t, "purges in the audit log", e.scalar(`SELECT count(*)::text FROM core.audit_log WHERE action = 'PURGE_PHOTOS'`), "3")
}

func TestHomeAndMyDocuments(t *testing.T) {
	e := setup(t)
	eng := e.login(siteEng, false)
	p := eng.submitPR(tiles, 10)
	type doc struct {
		Type, ID, DocNo, Status, Stage string
		WaitingOn                      []string
		Note                           *string
	}
	mine := func(c *client) doc {
		var docs []doc
		c.do("GET", "/api/v1/my-documents", nil, 200, &docs)
		for _, d := range docs {
			if d.ID == p.ID {
				return d
			}
		}
		return doc{}
	}
	d := mine(eng)
	equal(t, "waiting", fmt.Sprint(d.Type, d.Stage, d.WaitingOn), "SITE_PRWAITING[กิตติ ชัยวงศ์]")
	equal(t, "others do not see it as theirs", mine(e.login(pm, false)).ID, "")
	e.login(pm, false).decide(p, "RETURNED", "แนบแบบด้วย")
	d = mine(eng)
	equal(t, "returned to the creator", fmt.Sprint(d.Stage, *d.Note, len(d.WaitingOn)), "TODOแนบแบบด้วย0")

	type front struct {
		Cards []struct {
			Code  string
			Value json.Number
		}
		Projects []struct {
			Code               string
			UsedPct, Remaining *string
		}
	}
	for n := 1; n <= 26; n++ { // ทุกบทบาทเปิดหน้าแรกได้
		var f front
		e.login(user(n), true).do("GET", "/api/v1/home", nil, 200, &f)
		if n != 17 && n != 28 && len(f.Cards) == 0 {
			t.Errorf("user %d has no cards", n)
		}
		for _, x := range f.Projects {
			if n == 14 && (x.UsedPct != nil || x.Remaining != nil) {
				t.Error("site engineer must not see the budget (SRS 2.2)")
			}
			if n == 1 && x.UsedPct == nil {
				t.Error("MD must see the budget")
			}
		}
		if n == 6 {
			equal(t, "PM sees only their projects", len(f.Projects), 1)
		}
	}
}
