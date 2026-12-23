-- +goose Up
-- +goose StatementBegin

-- ---------------------------------------------------------------- แผนหลักหลายเวอร์ชัน (FR-2.3, TOA #15A/#15B)
-- ชื่องาน WBS น้ำหนัก และวันที่เป็นของแต่ละเวอร์ชัน ส่วน schedule_tasks เก็บตัวตนของงานและความคืบหน้าที่อนุมัติแล้ว
ALTER TABLE project.baseline_tasks
  ADD COLUMN seq integer,
  ADD COLUMN wbs_id uuid REFERENCES project.wbs_codes(id),
  ADD COLUMN name text,
  ADD COLUMN weight_pct numeric(7,4) CHECK (weight_pct >= 0);
UPDATE project.baseline_tasks b SET wbs_id = t.wbs_id, name = t.name, weight_pct = t.weight_pct, seq = n.no
FROM project.schedule_tasks t, (SELECT baseline_id, task_id, row_number() OVER (PARTITION BY baseline_id ORDER BY planned_start, task_id) AS no FROM project.baseline_tasks) n
WHERE t.id = b.task_id AND n.baseline_id = b.baseline_id AND n.task_id = b.task_id;
ALTER TABLE project.baseline_tasks
  ALTER COLUMN seq SET NOT NULL, ALTER COLUMN wbs_id SET NOT NULL, ALTER COLUMN name SET NOT NULL, ALTER COLUMN weight_pct SET NOT NULL,
  ADD UNIQUE (baseline_id, seq);
CREATE INDEX baseline_tasks_task ON project.baseline_tasks (task_id);
ALTER TABLE project.schedule_tasks DROP COLUMN wbs_id, DROP COLUMN name, DROP COLUMN weight_pct;
COMMENT ON TABLE project.schedule_tasks IS 'ตัวตนของงานที่ใช้ร่วมกันทุกเวอร์ชันของแผน และความคืบหน้าที่ PM อนุมัติแล้ว';

DROP TABLE project.task_dependencies;
CREATE TABLE project.baseline_dependencies (
  baseline_id    uuid NOT NULL,
  predecessor_id uuid NOT NULL,
  successor_id   uuid NOT NULL,
  kind           text NOT NULL CHECK (kind IN ('FS','SS','FF','SF')),
  lag_days       integer NOT NULL,
  PRIMARY KEY (baseline_id, predecessor_id, successor_id),
  FOREIGN KEY (baseline_id, predecessor_id) REFERENCES project.baseline_tasks(baseline_id, task_id),
  FOREIGN KEY (baseline_id, successor_id) REFERENCES project.baseline_tasks(baseline_id, task_id),
  CHECK (predecessor_id <> successor_id)
);
CREATE INDEX baseline_dependencies_successor ON project.baseline_dependencies (baseline_id, successor_id);

ALTER TABLE project.schedule_baselines
  ADD COLUMN version integer NOT NULL DEFAULT 1,
  ADD COLUMN delivery_date date,
  ADD COLUMN approved_at timestamptz;
COMMENT ON COLUMN project.schedule_baselines.delivery_date IS 'วันส่งมอบที่ใช้เลือกเส้นทาง TOA ตอนส่งอนุมัติ';
CREATE UNIQUE INDEX schedule_baselines_one_open ON project.schedule_baselines (project_id) WHERE status IN ('DRAFT','PENDING_APPROVAL','RETURNED');

-- FR-2.3 [Error]: แก้วันที่ baseline ตรงโดยไม่ผ่านคำขอปรับแผนไม่ได้
CREATE FUNCTION project.lock_baseline_parts() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF (TG_OP <> 'INSERT' AND EXISTS (SELECT 1 FROM project.schedule_baselines WHERE id = OLD.baseline_id AND status NOT IN ('DRAFT','RETURNED')))
     OR (TG_OP <> 'DELETE' AND EXISTS (SELECT 1 FROM project.schedule_baselines WHERE id = NEW.baseline_id AND status NOT IN ('DRAFT','RETURNED'))) THEN
    RAISE EXCEPTION 'baseline is locked, submit a re-baseline request' USING ERRCODE = 'check_violation', CONSTRAINT = 'baseline_locked';
  END IF;
  RETURN coalesce(NEW, OLD);
END $$;
CREATE TRIGGER lock_baseline BEFORE INSERT OR UPDATE OR DELETE ON project.baseline_tasks FOR EACH ROW EXECUTE FUNCTION project.lock_baseline_parts();
CREATE TRIGGER lock_baseline BEFORE INSERT OR UPDATE OR DELETE ON project.baseline_dependencies FOR EACH ROW EXECUTE FUNCTION project.lock_baseline_parts();
CREATE FUNCTION project.lock_baseline() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.status IN ('SUPERSEDED','REJECTED') OR (OLD.status = 'ACTIVE' AND (TG_OP = 'DELETE' OR NEW.status <> 'SUPERSEDED')) THEN
    RAISE EXCEPTION 'baseline is locked, submit a re-baseline request' USING ERRCODE = 'check_violation', CONSTRAINT = 'baseline_locked';
  END IF;
  RETURN coalesce(NEW, OLD);
END $$;
CREATE TRIGGER lock_baseline BEFORE UPDATE OR DELETE ON project.schedule_baselines FOR EACH ROW EXECUTE FUNCTION project.lock_baseline();

-- ---------------------------------------------------------------- รายงานประจำวัน (FR-2.2, NFR-1.2)
ALTER TABLE project.daily_reports
  ADD COLUMN doc_no text,
  ADD COLUMN manpower integer CHECK (manpower >= 0),
  ADD COLUMN obstacles text,
  ADD COLUMN version integer NOT NULL DEFAULT 1,
  ADD COLUMN approved_at timestamptz,
  ADD COLUMN device_captured_at timestamptz,
  ADD COLUMN monotonic_elapsed_ms bigint,
  ADD COLUMN last_server_offset_ms bigint,
  ADD COLUMN server_synced_at timestamptz NOT NULL DEFAULT now(),
  ADD COLUMN clock_suspect boolean NOT NULL DEFAULT false,
  DROP CONSTRAINT daily_reports_status_check,
  ADD CONSTRAINT daily_reports_status_check CHECK (status IN ('DRAFT','PENDING_L1_APPROVAL','RETURNED','REJECTED','APPROVED'));
UPDATE project.daily_reports SET doc_no = id::text;
ALTER TABLE project.daily_reports ALTER COLUMN doc_no SET NOT NULL, ADD UNIQUE (doc_no);
CREATE INDEX daily_reports_project_date ON project.daily_reports (project_id, report_date DESC);
COMMENT ON COLUMN project.daily_reports.delayed_sync IS 'NFR-1.2: sync ช้ากว่า 24 ชั่วโมงหลังบันทึก';
COMMENT ON COLUMN project.daily_reports.clock_suspect IS 'เวลาที่บันทึกอยู่ในอนาคตเมื่อเทียบกับเซิร์ฟเวอร์ แสดงว่านาฬิกาเครื่องถูกปรับ';

ALTER TABLE project.progress_entries ALTER COLUMN previous_pct DROP NOT NULL;
COMMENT ON COLUMN project.progress_entries.previous_pct IS 'ค่าที่อนุมัติแล้ว ณ ตอนส่ง ว่างในฉบับร่าง เพราะบังคับเหตุผลเมื่อส่งเท่านั้น (FR-2.2)';
CREATE INDEX progress_entries_task ON project.progress_entries (task_id);

CREATE TABLE project.daily_report_photos (
  attachment_id uuid PRIMARY KEY REFERENCES core.attachments(id),
  report_id     uuid NOT NULL REFERENCES project.daily_reports(id),
  task_id       uuid REFERENCES project.schedule_tasks(id)
);
CREATE INDEX daily_report_photos_report ON project.daily_report_photos (report_id);
ALTER TABLE core.attachments ADD COLUMN clock_suspect boolean NOT NULL DEFAULT false;

CREATE FUNCTION project.lock_report_parts() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF (TG_OP <> 'INSERT' AND EXISTS (SELECT 1 FROM project.daily_reports WHERE id = OLD.report_id AND status NOT IN ('DRAFT','RETURNED')))
     OR (TG_OP <> 'DELETE' AND EXISTS (SELECT 1 FROM project.daily_reports WHERE id = NEW.report_id AND status NOT IN ('DRAFT','RETURNED'))) THEN
    RAISE EXCEPTION 'daily report is locked' USING ERRCODE = 'check_violation', CONSTRAINT = 'daily_report_locked';
  END IF;
  RETURN coalesce(NEW, OLD);
END $$;
CREATE TRIGGER lock_report BEFORE INSERT OR UPDATE OR DELETE ON project.progress_entries FOR EACH ROW EXECUTE FUNCTION project.lock_report_parts();
CREATE TRIGGER lock_report BEFORE INSERT OR UPDATE OR DELETE ON project.daily_report_photos FOR EACH ROW EXECUTE FUNCTION project.lock_report_parts();
CREATE FUNCTION project.lock_report() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.status IN ('APPROVED','REJECTED') THEN
    RAISE EXCEPTION 'daily report is locked' USING ERRCODE = 'check_violation', CONSTRAINT = 'daily_report_locked';
  END IF;
  RETURN coalesce(NEW, OLD);
END $$;
CREATE TRIGGER lock_report BEFORE UPDATE OR DELETE ON project.daily_reports FOR EACH ROW EXECUTE FUNCTION project.lock_report();

GRANT SELECT, INSERT, UPDATE, DELETE ON project.baseline_dependencies, project.daily_report_photos TO ecms_app;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP TRIGGER lock_report ON project.daily_reports;
DROP TRIGGER lock_report ON project.progress_entries;
DROP TABLE project.daily_report_photos;
DROP FUNCTION project.lock_report, project.lock_report_parts;
DROP INDEX project.progress_entries_task, project.daily_reports_project_date;
UPDATE project.progress_entries SET previous_pct = 0 WHERE previous_pct IS NULL;
ALTER TABLE project.progress_entries ALTER COLUMN previous_pct SET NOT NULL;
UPDATE project.daily_reports SET status = 'RETURNED' WHERE status = 'REJECTED';
ALTER TABLE project.daily_reports DROP COLUMN doc_no, DROP COLUMN manpower, DROP COLUMN obstacles, DROP COLUMN version, DROP COLUMN approved_at,
  DROP COLUMN device_captured_at, DROP COLUMN monotonic_elapsed_ms, DROP COLUMN last_server_offset_ms, DROP COLUMN server_synced_at, DROP COLUMN clock_suspect,
  DROP CONSTRAINT daily_reports_status_check,
  ADD CONSTRAINT daily_reports_status_check CHECK (status IN ('DRAFT','PENDING_L1_APPROVAL','RETURNED','APPROVED'));
ALTER TABLE core.attachments DROP COLUMN clock_suspect;

DROP TRIGGER lock_baseline ON project.schedule_baselines;
DROP TRIGGER lock_baseline ON project.baseline_tasks;
DROP TABLE project.baseline_dependencies;
DROP FUNCTION project.lock_baseline, project.lock_baseline_parts;
DROP INDEX project.schedule_baselines_one_open, project.baseline_tasks_task;
ALTER TABLE project.schedule_baselines DROP COLUMN version, DROP COLUMN delivery_date, DROP COLUMN approved_at;
CREATE TABLE project.task_dependencies (
  predecessor_id uuid NOT NULL REFERENCES project.schedule_tasks(id),
  successor_id   uuid NOT NULL REFERENCES project.schedule_tasks(id),
  kind           text NOT NULL DEFAULT 'FS' CHECK (kind IN ('FS','SS','FF','SF')),
  lag_days       integer NOT NULL DEFAULT 0,
  PRIMARY KEY (predecessor_id, successor_id),
  CHECK (predecessor_id <> successor_id)
);
GRANT SELECT, INSERT, UPDATE, DELETE ON project.task_dependencies TO ecms_app;
ALTER TABLE project.schedule_tasks ADD COLUMN wbs_id uuid REFERENCES project.wbs_codes(id), ADD COLUMN name text, ADD COLUMN weight_pct numeric(7,4) CHECK (weight_pct >= 0);
UPDATE project.schedule_tasks t SET wbs_id = b.wbs_id, name = b.name, weight_pct = b.weight_pct
FROM (SELECT DISTINCT ON (bt.task_id) bt.* FROM project.baseline_tasks bt JOIN project.schedule_baselines s ON s.id = bt.baseline_id ORDER BY bt.task_id, s.status = 'ACTIVE' DESC, s.revision DESC) b
WHERE b.task_id = t.id;
ALTER TABLE project.schedule_tasks ALTER COLUMN wbs_id SET NOT NULL, ALTER COLUMN name SET NOT NULL, ALTER COLUMN weight_pct SET NOT NULL;
ALTER TABLE project.baseline_tasks DROP COLUMN seq, DROP COLUMN wbs_id, DROP COLUMN name, DROP COLUMN weight_pct;
-- +goose StatementEnd
