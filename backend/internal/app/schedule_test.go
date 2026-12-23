package app

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/xuri/excelize/v2"
)

const (
	activePlan = "/api/v1/schedule-baselines/81000000-0000-0000-0000-000000000002"
	concrete13 = "80000000-0000-0000-0000-000000000003" // อนุมัติแล้ว 80%
	concrete46 = "80000000-0000-0000-0000-000000000005" // ยังไม่เริ่ม
)

type planTask struct {
	ID, Name, WBSCode, WeightPct, PlannedStart, PlannedFinish, Predecessors string
	PhysicalPct, PlannedPct                                                 string
	PreviousStart, ActualStart, ActualFinish                                *string
	IsCritical, IsLate                                                      bool
}

type baseline struct {
	document
	DocNo           string
	AffectsDelivery bool
	Tasks           []planTask
	RemovedTasks    []struct{ Name string }
}

type timelineProject struct {
	ID, Code, PhysicalPct string
	Revision              *int
	LateTasks             int
	Tasks                 []planTask
}

func (c *client) timeline(query string) []timelineProject {
	c.env.t.Helper()
	var out []timelineProject
	c.do("GET", "/api/v1/timeline"+query, nil, 200, &out)
	return out
}

func taskRow(name, weight, start, finish, predecessors string) m {
	return m{"id": nil, "wbsCode": "03-100", "name": name, "weightPct": weight, "plannedStart": start, "plannedFinish": finish, "predecessors": predecessors}
}

// planBody คัดลอกแผนที่ใช้งานอยู่ของโครงการ A เพื่อขอปรับ
func (c *client) planBody() (m, []m) {
	c.env.t.Helper()
	var b baseline
	c.do("GET", activePlan, nil, 200, &b)
	var rows []m
	for _, t := range b.Tasks {
		rows = append(rows, m{"id": t.ID, "wbsCode": t.WBSCode, "name": t.Name, "weightPct": t.WeightPct, "plannedStart": t.PlannedStart, "plannedFinish": t.PlannedFinish, "predecessors": t.Predecessors})
	}
	return m{"projectId": projectA, "reason": "ปรับแผน", "tasks": rows}, rows
}

const plans = "/api/v1/schedule-baselines"

// TC-SCH-004
func TestRebaseline(t *testing.T) {
	e := setup(t)
	manager := e.login(pm, false)
	body, rows := manager.planBody()
	manager.fails("PUT", activePlan, with(body, m{"version": 1}), 409, "BASELINE_LOCKED")
	e.login(siteEng, false).fails("POST", plans, body, 403, "FORBIDDEN")
	e.login(pmB, false).fails("POST", plans, body, 403, "FORBIDDEN")
	if _, err := e.owner.Exec(`UPDATE project.baseline_tasks SET planned_finish = planned_finish + 1 WHERE task_id = $1`, concrete13); err == nil {
		t.Error("database must reject direct edits of an active baseline")
	}

	// 15A: ไม่เลยวันส่งมอบ (โครงการ A ยังไม่มีสัญญา จึงใช้วันสิ้นสุดโครงการ 2027-08-31)
	var b baseline
	manager.do("POST", plans, body, 201, &b)
	manager.invalid("POST", plans, body, "projectId")
	manager.submit(plans+"/"+b.ID, b.Version).check(t, "PENDING_APPROVAL", "15A 1:วิชัย เรืองเดช")
	lead := e.login(seniorPM, true)
	if d := lead.approve(plans+"/"+b.ID, "RETURNED"); d.Status != "RETURNED" {
		t.Fatalf("status = %s", d.Status)
	}

	// 15B: เลื่อนวันจบเลยวันส่งมอบ
	last := rows[len(rows)-1]
	last["plannedFinish"] = "2027-09-15"
	manager.do("GET", plans+"/"+b.ID, nil, 200, &b)
	manager.do("PUT", plans+"/"+b.ID, with(body, m{"version": b.Version}), 200, &b)
	if !b.AffectsDelivery || !b.CanEdit {
		t.Fatalf("draft must show the delivery impact: %+v", b.document)
	}
	manager.submit(plans+"/"+b.ID, b.Version).check(t, "PENDING_APPROVAL", "15B 1:วิชัย เรืองเดช 2:ธีรพงศ์ วัฒนกิจ")
	lead.approve(plans+"/"+b.ID, "APPROVED")
	if got := manager.timeline("?projectId=" + projectA); *got[0].Revision != 2 {
		t.Fatal("the plan changed before the last approval")
	}
	if d := e.login(md, true).approve(plans+"/"+b.ID, "APPROVED"); d.Status != "ACTIVE" {
		t.Fatalf("status = %s", d.Status)
	}
	got := manager.timeline("?projectId=" + projectA)[0]
	if *got.Revision != 3 || got.Tasks[2].PhysicalPct != "80" {
		t.Errorf("new plan = R%d, progress %s", *got.Revision, got.Tasks[2].PhysicalPct)
	}
	var old document
	manager.do("GET", activePlan, nil, 200, &old)
	if old.Status != "SUPERSEDED" {
		t.Errorf("old baseline = %s", old.Status)
	}
}

func TestPlanValidation(t *testing.T) {
	e := setup(t)
	manager := e.login(pm, false)
	body, rows := manager.planBody()
	replace := func(tasks ...m) m { return with(body, m{"tasks": tasks}) }
	a, b := taskRow("ก", "50", "2027-01-01", "2027-01-10", ""), taskRow("ข", "50", "2027-01-11", "2027-01-20", "1")
	manager.invalid("POST", plans, replace(a, with(b, m{"plannedStart": "2027-01-10"})), "tasks.1.plannedStart")
	manager.invalid("POST", plans, replace(with(a, m{"predecessors": "2"}), b), "tasks.0.predecessors")
	manager.invalid("POST", plans, replace(with(a, m{"wbsCode": "99", "name": "", "weightPct": "101"}), with(b, m{"plannedFinish": "2027-01-01"})),
		"tasks.0.wbsCode", "tasks.0.name", "tasks.0.weightPct", "tasks.1.plannedFinish")
	manager.invalid("POST", plans, replace(rows[0], rows[0]), "tasks.1.name")
	manager.invalid("POST", plans, replace(with(a, m{"id": uuid.NewString()})), "tasks.0.name")

	// ส่งไม่ได้เมื่อน้ำหนักไม่ครบ 100 หรือตัดงานที่เริ่มแล้วออก
	var d baseline
	manager.do("POST", plans, replace(a, with(b, m{"weightPct": "49.9999"})), 201, &d)
	manager.invalid("POST", plans+"/"+d.ID+"/submit", m{"version": d.Version}, "tasks", "removedTasks")
	if len(d.RemovedTasks) != 8 || !d.Tasks[0].IsCritical || !d.Tasks[1].IsCritical {
		t.Errorf("removed %d, tasks %+v", len(d.RemovedTasks), d.Tasks)
	}
	var orphans int
	manager.do("PUT", plans+"/"+d.ID, with(replace(rows...), m{"version": d.Version}), 200, &d)
	must(t, e.owner.QueryRow(`SELECT count(*) FROM project.schedule_tasks t WHERE NOT EXISTS (SELECT 1 FROM project.baseline_tasks b WHERE b.task_id = t.id)`).Scan(&orphans))
	if orphans != 0 {
		t.Errorf("%d orphan tasks", orphans)
	}
}

// งานเริ่มหรือวันส่งมอบเปลี่ยนระหว่างรออนุมัติ ผู้อนุมัติต้องส่งกลับ
func TestPlanGoesStaleWhilePending(t *testing.T) {
	e := setup(t)
	manager, lead := e.login(pm, false), e.login(seniorPM, true)
	body, rows := manager.planBody()
	var b baseline
	kept := []m{}
	for _, r := range rows {
		if r["id"] != concrete46 {
			kept = append(kept, with(r, m{"predecessors": ""}))
		}
	}
	kept[0]["weightPct"] = "33"
	manager.do("POST", plans, with(body, m{"tasks": kept}), 201, &b)
	b.document = manager.submit(plans+"/"+b.ID, b.Version)
	decide := "/api/v1/approvals/" + b.Route.ID + "/decision"
	exec(t, e, `UPDATE project.schedule_tasks SET physical_pct = 5 WHERE id = $1`, concrete46)
	lead.fails("POST", decide, m{"decision": "APPROVED", "comment": ""}, 409, "TASKS_STARTED")
	exec(t, e, `UPDATE project.schedule_tasks SET physical_pct = 0 WHERE id = $1`, concrete46)
	exec(t, e, `UPDATE project.projects SET end_date = '2027-08-01' WHERE id = $1`, projectA)
	lead.fails("POST", decide, m{"decision": "APPROVED", "comment": ""}, 409, "DELIVERY_CHANGED")
	if d := lead.approve(plans+"/"+b.ID, "RETURNED"); d.Status != "RETURNED" {
		t.Errorf("status = %s", d.Status)
	}
}

type parsedPlan struct {
	Tasks  []planTask
	Errors []struct {
		Row     int
		Message string
	}
}

func (c *client) parsePlan(project string, file []byte, want int) parsedPlan {
	c.env.t.Helper()
	req, err := http.NewRequest("POST", c.env.url+plans+"/parse?projectId="+project, bytes.NewReader(file))
	must(c.env.t, err)
	res, err := c.http.Do(req)
	must(c.env.t, err)
	defer res.Body.Close()
	var out parsedPlan
	if res.StatusCode != want {
		c.env.t.Fatalf("parse = %d, want %d", res.StatusCode, want)
	}
	must(c.env.t, json.NewDecoder(res.Body).Decode(&out))
	return out
}

func TestPlanFile(t *testing.T) {
	e := setup(t)
	manager := e.login(pm, false)

	// ไฟล์แม่แบบมีแผนปัจจุบัน นำกลับเข้ามาแล้วงานต้องผูกกับงานเดิม
	status, file := manager.send("GET", plans+"/template?projectId="+projectA, nil, nil)
	if status != 200 {
		t.Fatalf("template = %d", status)
	}
	_, rows := manager.planBody()
	got := manager.parsePlan(projectA, file, 200)
	if len(got.Errors) != 0 || len(got.Tasks) != len(rows) {
		t.Fatalf("round trip = %+v", got)
	}
	for i, task := range got.Tasks {
		if r := rows[i]; task.ID != r["id"] || task.PlannedStart != r["plannedStart"] || task.PlannedFinish != r["plannedFinish"] || task.Predecessors != r["predecessors"] || task.WeightPct != r["weightPct"] {
			t.Errorf("task %d = %+v, want %v", i, task, r)
		}
	}
	f, err := excelize.OpenReader(bytes.NewReader(file))
	must(t, err)
	if v, _ := f.GetCellValue("แผนงาน", "E2"); v != "2026-06-01" {
		t.Errorf("date cell shows %q", v)
	}
	f.Close()

	// CSV หัวตารางแบบ Microsoft Project ปี พ.ศ. และเลขลำดับที่ไม่เรียงต่อกัน
	table := func(rows ...[]string) []byte {
		var buf bytes.Buffer
		must(t, csv.NewWriter(&buf).WriteAll(append([][]string{{"ID", "Task Name", "WBS", "Weight", "Start", "Finish", "Predecessors"}}, rows...)))
		return buf.Bytes()
	}
	got = manager.parsePlan(projectA, table(
		[]string{"10", "งานใหม่", "03-100", "40%", "29/2/2571", "5/3/2571", ""},
		[]string{"25", "งานต่อ", "03-100", "60", "2028-03-08", "2028-03-09", "10FS+2 days"}), 200)
	if len(got.Errors) != 0 || got.Tasks[0].PlannedStart != "2028-02-29" || got.Tasks[1].Predecessors != "1FS+2 days" || got.Tasks[0].ID != "" {
		t.Fatalf("csv = %+v", got)
	}
	got = manager.parsePlan(projectA, table(
		[]string{"1", "ก", "XX", "a", "2027-01-05", "2027-01-01", ""},
		[]string{"2", "ข", "03-100", "1", "31/2/2570", "2027-01-01", "9"}), 200)
	var rowsWithErrors []int
	for _, p := range got.Errors {
		rowsWithErrors = append(rowsWithErrors, p.Row)
	}
	if len(got.Tasks) != 0 || len(got.Errors) != 5 || rowsWithErrors[0] != 2 {
		t.Errorf("errors = %+v", got.Errors)
	}
	manager.parsePlan(projectA, []byte("a,b\n1,2\n"), 422)
}

// TC-PMO-003
func TestTimelineScopeAndProgress(t *testing.T) {
	e := setup(t)
	if got := e.login(pmB, false).timeline("?projectId=" + projectA); len(got) != 0 {
		t.Errorf("PM B sees project A: %+v", got)
	}
	if got := e.login(pmB, false).timeline(""); len(got) != 1 || got[0].ID != projectB {
		t.Errorf("PM B timeline = %+v", got)
	}
	all := e.login(md, true).timeline("")
	if len(all) != 3 || len(all[0].Tasks) != 8 || all[1].Revision != nil {
		t.Fatalf("timeline = %+v", all)
	}
	a := all[0]
	if a.PhysicalPct != "45" { // 15 + 12 + 20×80% + 8×25%
		t.Errorf("physical = %s", a.PhysicalPct)
	}
	if a.LateTasks < 1 || !a.Tasks[2].IsLate || a.Tasks[0].IsLate || !a.Tasks[2].IsCritical || a.Tasks[0].PlannedPct != "100" {
		t.Errorf("tasks = %+v", a.Tasks)
	}
}

type report struct {
	document
	DocNo                     string
	DelayedSync, ClockSuspect bool
	Entries                   []struct{ TaskID, PreviousPct, NewPct string }
	Photos                    []struct {
		ID       string
		Latitude *float64
	}
}

func capture(at time.Time) m {
	return m{"deviceCapturedAt": at.Format(time.RFC3339), "monotonicElapsedMs": 1000, "lastServerOffsetMs": 0, "lastServerSyncAt": at.Add(-time.Second).Format(time.RFC3339)}
}

func reportBody(date string, entries ...m) m {
	return with(capture(time.Now()), m{"id": uuid.NewString(), "projectId": projectA, "reportDate": date, "weather": "แดดจัด", "manpower": 20, "obstacles": "", "note": "", "entries": entries})
}

func progress(task, pct, reason string) m { return m{"taskId": task, "newPct": pct, "reason": reason} }

var jpeg = append([]byte("\xff\xd8\xff\xe0\x00\x10JFIF\x00"), bytes.Repeat([]byte{1}, 100)...)

func photoMeta(task any) m {
	return with(capture(time.Now()), m{"taskId": task, "source": "IN_APP_CAMERA", "mockLocation": false, "latitude": 13.75, "longitude": 100.5})
}

func (c *client) upload(path string, meta m, file []byte) (int, string) {
	c.env.t.Helper()
	var body bytes.Buffer
	w := multipart.NewWriter(&body)
	raw, err := json.Marshal(meta)
	must(c.env.t, err)
	must(c.env.t, w.WriteField("meta", string(raw)))
	part, err := w.CreateFormFile("file", "photo.jpg")
	must(c.env.t, err)
	_, err = part.Write(file)
	must(c.env.t, err)
	must(c.env.t, w.Close())
	req, err := http.NewRequest("PUT", c.env.url+path, &body)
	must(c.env.t, err)
	req.Header.Set("Content-Type", w.FormDataContentType())
	res, err := c.http.Do(req)
	must(c.env.t, err)
	defer res.Body.Close()
	var e struct{ Code string }
	_ = json.NewDecoder(res.Body).Decode(&e)
	return res.StatusCode, e.Code
}

const reports = "/api/v1/daily-reports"

// file สร้างรายงานพร้อมรูปของทุกงานแล้วส่งอนุมัติ
func (c *client) file(body m) report {
	c.env.t.Helper()
	var r report
	c.do("POST", reports, body, 201, &r)
	for _, en := range r.Entries {
		if status, code := c.upload(reports+"/"+r.ID+"/photos/"+uuid.NewString(), photoMeta(en.TaskID), jpeg); status != 204 {
			c.env.t.Fatalf("upload = %d %s", status, code)
		}
	}
	c.do("POST", reports+"/"+r.ID+"/submit", m{"version": r.Version}, 200, &r)
	return r
}

func (c *client) physical(task string) (pct string, start, finish *string) {
	c.env.t.Helper()
	for _, t := range c.timeline("?projectId=" + projectA)[0].Tasks {
		if t.ID == task {
			return t.PhysicalPct, t.ActualStart, t.ActualFinish
		}
	}
	c.env.t.Fatal("task not found")
	return
}

func TestDailyReport(t *testing.T) {
	e := setup(t)
	site, manager := e.login(siteEng, false), e.login(pm, false)
	manager.fails("POST", reports, reportBody("2026-12-01", progress(concrete13, "85", "")), 403, "FORBIDDEN") // PM ไม่ใช่ผู้รายงาน
	e.login(siteStore, false).fails("POST", reports, reportBody("2026-12-01"), 403, "FORBIDDEN")
	site.invalid("POST", reports, with(reportBody("2099-01-01", progress(uuid.NewString(), "101", "")), m{"deviceCapturedAt": nil}),
		"reportDate", "entries.0.taskId", "entries.0.newPct", "deviceCapturedAt")

	var r report
	body := reportBody("2026-12-23", progress(concrete13, "70", ""))
	site.do("POST", reports, body, 201, &r)
	path := reports + "/" + r.ID
	manager.fails("GET", path, nil, 404, "NOT_FOUND") // ฉบับร่างเห็นเฉพาะผู้เขียน

	// ลดลงโดยไม่มีเหตุผล และไม่มีรูป
	site.invalid("POST", path+"/submit", m{"version": r.Version}, "progress.0.reason", "progress.0.photo")
	edit := m{"reportDate": "2026-12-23", "weather": "", "manpower": nil, "obstacles": "", "note": "", "entries": []m{progress(concrete13, "70", "วัดปริมาณใหม่")}, "version": r.Version}
	site.do("PUT", path, edit, 200, &r)
	photo := path + "/photos/" + uuid.NewString()
	for name, c := range map[string]struct {
		meta m
		file []byte
		code string
	}{
		"mock location": {with(photoMeta(concrete13), m{"mockLocation": true}), jpeg, "MOCK_LOCATION"},
		"gallery":       {with(photoMeta(concrete13), m{"source": "ATTACHED_FROM_FILE"}), jpeg, "CAMERA_ONLY"},
		"not a photo":   {photoMeta(concrete13), []byte("<html>"), "PHOTO_TYPE"},
		"no metadata":   {m{}, jpeg, "INVALID_INPUT"},
		"other task":    {photoMeta(concrete46), jpeg, "INVALID_INPUT"},
		"too large":     {photoMeta(concrete13), append(bytes.Clone(jpeg), make([]byte, 6<<20)...), "PHOTO_TOO_LARGE"},
	} {
		if status, code := site.upload(photo, c.meta, c.file); code != c.code {
			t.Errorf("%s = %d %s, want %s", name, status, code, c.code)
		}
	}
	for range 2 { // สัญญาณหลุดแล้วส่งซ้ำ
		if status, code := site.upload(photo, photoMeta(concrete13), jpeg); status != 204 {
			t.Fatalf("upload = %d %s", status, code)
		}
	}
	if status, code := site.upload(photo, photoMeta(concrete13), append(bytes.Clone(jpeg), 2)); code != "PHOTO_EXISTS" {
		t.Errorf("different photo with the same id = %d %s", status, code)
	}
	site.do("POST", path+"/submit", m{"version": r.Version}, 200, &r)
	r.check(t, "PENDING_L1_APPROVAL", "FR-2.2 1:กิตติ ชัยวงศ์")
	if len(r.Photos) != 1 || r.Entries[0].PreviousPct != "80" {
		t.Errorf("report = %+v", r)
	}
	if _, code := site.upload(path+"/photos/"+uuid.NewString(), photoMeta(concrete13), jpeg); code != "CHANGED" {
		t.Errorf("photo added while waiting for approval: %s", code)
	}
	if pct, _, _ := site.physical(concrete13); pct != "80" {
		t.Fatalf("master timeline changed before approval: %s", pct)
	}
	if status, got := manager.send("GET", photo, nil, nil); status != 200 || !bytes.Equal(got, jpeg) {
		t.Errorf("photo = %d, %d bytes", status, len(got))
	}
	e.login(pmB, false).fails("GET", photo, nil, 404, "NOT_FOUND")
	var seen report
	e.login(buyer, false).do("GET", path, nil, 200, &seen)
	if seen.Photos[0].Latitude != nil {
		t.Error("buyer must not see where the photo was taken")
	}
	manager.approve(path, "APPROVED")
	if pct, _, _ := site.physical(concrete13); pct != "70" {
		t.Errorf("progress = %s, want 70", pct)
	}
	if _, err := e.owner.Exec(`UPDATE project.progress_entries SET new_pct = 99 WHERE report_id = $1`, r.ID); err == nil {
		t.Error("database must reject edits of an approved report")
	}
}

// รายงานออฟไลน์อาจ sync และอนุมัติสลับวัน ค่าของวันล่าสุดต้องไม่ถูกทับ
func TestReportsApprovedOutOfOrder(t *testing.T) {
	e := setup(t)
	site, manager := e.login(siteEng, false), e.login(pm, false)
	first := site.file(reportBody("2026-12-19", progress(concrete46, "20", "")))
	second := site.file(reportBody("2026-12-20", progress(concrete46, "100", "")))
	lower := site.file(reportBody("2026-12-21", progress(concrete46, "90", "")))
	manager.approve(reports+"/"+second.ID, "APPROVED")
	manager.approve(reports+"/"+first.ID, "APPROVED")
	pct, start, finish := site.physical(concrete46)
	if pct != "100" || start == nil || *start != "2026-12-19" || finish == nil || *finish != "2026-12-20" {
		t.Errorf("progress = %s %v %v", pct, start, finish)
	}
	// ตอนส่งยังไม่มีค่าที่สูงกว่า แต่ตอนอนุมัติมีแล้ว
	manager.do("GET", reports+"/"+lower.ID, nil, 200, &lower)
	decide := "/api/v1/approvals/" + lower.Route.ID + "/decision"
	manager.fails("POST", decide, m{"decision": "APPROVED", "comment": ""}, 409, "PROGRESS_DECREASED")
}

func TestOfflineSync(t *testing.T) {
	e := setup(t)
	site := e.login(siteEng, false)
	var r report
	body := with(reportBody("2026-12-01", progress(concrete13, "80", "")), capture(time.Now().Add(-25*time.Hour)))
	key := http.Header{"Idempotency-Key": {"sync-1"}}
	for range 2 {
		status, raw := site.send("POST", reports, body, key)
		if status != 201 {
			t.Fatalf("create = %d %s", status, raw)
		}
		must(t, json.Unmarshal(raw, &r))
	}
	if r.ID != body["id"] || !r.DelayedSync || r.ClockSuspect || !strings.HasPrefix(r.DocNo, "DR-") {
		t.Errorf("report = %+v", r)
	}
	site.fails("POST", reports, with(body, m{"note": "แก้หลังส่ง"}), 409, "ALREADY_SYNCED")
	site.do("POST", reports, with(reportBody("2026-12-01"), capture(time.Now().Add(time.Hour))), 201, &r)
	if !r.ClockSuspect {
		t.Error("a capture time in the future must be flagged")
	}
	photo := reports + "/" + r.ID + "/photos/" + uuid.NewString()
	if status, code := site.upload(photo, photoMeta(nil), jpeg); status != 204 {
		t.Fatalf("upload = %d %s", status, code)
	}
	site.do("DELETE", photo, nil, 204, nil)
	site.fails("GET", photo, nil, 404, "NOT_FOUND")
}

// NFR-4.1: 50 โครงการ × 500 งาน ภายใน 3 วินาทีที่ p95 รันเมื่อตั้ง TIMELINE_LOAD=1 เพราะเวลาขึ้นกับเครื่อง
func TestTimelineLoad(t *testing.T) {
	if os.Getenv("TIMELINE_LOAD") == "" {
		t.Skip("set TIMELINE_LOAD=1 to measure")
	}
	e := setup(t)
	loadTimeline(t, e)
	c := e.login(md, true)
	var worst time.Duration
	var size int
	for range 20 {
		start := time.Now()
		status, body := c.send("GET", "/api/v1/timeline", nil, nil)
		worst, size = max(worst, time.Since(start)), len(body)
		if status != 200 {
			t.Fatal(status)
		}
	}
	t.Logf("50 projects x 500 tasks: %d KB, slowest of 20 = %v", size/1024, worst)
	if worst > 3*time.Second {
		t.Error("slower than NFR-4.1")
	}
}
