package app

import "testing"

// loadTimeline เพิ่มโครงการให้ครบ 50 โครงการ โครงการละ 500 งาน
func loadTimeline(t *testing.T, e *env) {
	t.Helper()
	exec(t, e, `
		INSERT INTO project.projects (code, name, client_name, status, pm_id, senior_pm_id, start_date, end_date, created_by)
		SELECT 'L-' || lpad(n::text, 4, '0'), 'โครงการทดสอบ ' || n, 'ลูกค้า', 'ACTIVE', $1::uuid, $2::uuid, '2026-01-01', '2027-12-31', $2::uuid FROM generate_series(1, 47) n`, pm, seniorPM)
	exec(t, e, `UPDATE project.schedule_baselines SET status = 'SUPERSEDED' WHERE status = 'ACTIVE'`)
	exec(t, e, `INSERT INTO project.schedule_baselines (project_id, revision, reason, status, created_by) SELECT id, 9, 'load', 'DRAFT', $1::uuid FROM project.projects`, pm)
	exec(t, e, `INSERT INTO project.schedule_tasks (project_id, physical_pct) SELECT p.id, n % 101 FROM project.projects p, generate_series(1, 500) n`)
	exec(t, e, `
		INSERT INTO project.baseline_tasks (baseline_id, task_id, seq, wbs_id, name, weight_pct, planned_start, planned_finish, is_critical)
		SELECT b.id, t.id, t.n, $1::uuid, 'งานทดสอบลำดับที่ ' || t.n, 0.2, date '2026-01-01' + t.n::int, date '2026-01-20' + t.n::int, t.n % 5 = 0
		FROM project.schedule_baselines b JOIN (SELECT id, project_id, row_number() OVER (PARTITION BY project_id ORDER BY id) AS n FROM project.schedule_tasks
		  WHERE NOT EXISTS (SELECT 1 FROM project.baseline_tasks x WHERE x.task_id = schedule_tasks.id)) t ON t.project_id = b.project_id
		WHERE b.revision = 9`, concrete)
	exec(t, e, `UPDATE project.schedule_baselines SET status = 'ACTIVE' WHERE revision = 9`)
	exec(t, e, `ANALYZE`)
}
