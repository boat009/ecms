-- +goose Up
-- +goose StatementBegin

-- ---------------------------------------------------------------- สัญญาผู้รับเหมาช่วง (FR-3.6, TOA #5 และ #6)
ALTER TABLE subcon.contracts
  ADD COLUMN revision integer NOT NULL DEFAULT 0,
  ADD COLUMN close_reason text,
  ADD CONSTRAINT contracts_rates_check CHECK (vat_pct BETWEEN 0 AND 100 AND wht_pct BETWEEN 0 AND 100),
  ADD CONSTRAINT contracts_warranty_check CHECK (retention_pct = 0 OR warranty_until IS NOT NULL);
ALTER TABLE subcon.contract_lines ADD COLUMN line_no integer NOT NULL;
CREATE INDEX contract_lines_contract ON subcon.contract_lines (contract_id);
CREATE TABLE subcon.contract_commitments (
  contract_id uuid NOT NULL REFERENCES subcon.contracts(id),
  wbs_id      uuid NOT NULL REFERENCES project.wbs_codes(id),
  amount      numeric(18,2) NOT NULL CHECK (amount >= 0),
  PRIMARY KEY (contract_id, wbs_id)
);
COMMENT ON TABLE subcon.contract_commitments IS 'ยอด Committed ของสัญญาที่ยังค้างในงบแต่ละ WBS ลดลงเมื่อรับรองงวด ปิดยอด หรือยกเลิก';
CREATE TABLE subcon.contract_revisions (
  contract_id uuid NOT NULL REFERENCES subcon.contracts(id),
  revision    integer NOT NULL,
  snapshot    jsonb NOT NULL,
  reason      text NOT NULL,
  created_by  uuid NOT NULL REFERENCES iam.users(id),
  created_at  timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (contract_id, revision)
);

-- ---------------------------------------------------------------- เบิกงวด (FR-3.6, TOA #7)
ALTER TABLE subcon.ipcs
  ADD COLUMN version integer NOT NULL DEFAULT 1,
  ADD COLUMN note text NOT NULL DEFAULT '',
  DROP CONSTRAINT ipcs_status_check,
  ADD CONSTRAINT ipcs_status_check CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','CERTIFIED','POSTED_TO_AP','CANCELLED')),
  DROP CONSTRAINT ipcs_check1,
  ADD CONSTRAINT ipcs_inspection_check CHECK (status IN ('DRAFT','RETURNED','CANCELLED') OR inspection_id IS NOT NULL);
CREATE UNIQUE INDEX ipcs_one_open ON subcon.ipcs (contract_id) WHERE status IN ('DRAFT','PENDING_APPROVAL','RETURNED');
CREATE UNIQUE INDEX ipcs_inspection_once ON subcon.ipcs (inspection_id) WHERE status NOT IN ('REJECTED','CANCELLED');
ALTER TABLE subcon.ipc_lines ADD COLUMN cumulative_pct numeric(7,4) NOT NULL CHECK (cumulative_pct > 0 AND cumulative_pct <= 100);
COMMENT ON COLUMN subcon.ipc_lines.cumulative_pct IS 'ผลงานสะสมถึงงวดนี้ หน้างานกรอกเป็นร้อยละเพราะไม่มีสิทธิ์เห็นมูลค่าสัญญา ยอดเงินคำนวณในเซิร์ฟเวอร์';

-- ---------------------------------------------------------------- คืนเงินประกันผลงาน (TOA #12)
ALTER TABLE subcon.retention_releases
  ADD COLUMN project_id uuid NOT NULL REFERENCES project.projects(id),
  ADD COLUMN note text NOT NULL DEFAULT '',
  ADD COLUMN version integer NOT NULL DEFAULT 1;
CREATE INDEX retention_releases_contract ON subcon.retention_releases (contract_id);
ALTER TABLE finance.ap_invoices
  ADD COLUMN retention_release_id uuid UNIQUE REFERENCES subcon.retention_releases(id),
  DROP CONSTRAINT ap_invoices_check,
  ADD CONSTRAINT ap_invoices_source_check CHECK (num_nonnulls(po_id, ipc_id, retention_release_id) = 1);
COMMENT ON COLUMN finance.ap_invoices.net_amount IS 'ยอดก่อน VAT หลังหักเงินล่วงหน้าและเงินประกัน ยอดจ่ายคือ net_amount + vat_amount - wht_amount';

-- ---------------------------------------------------------------- งานเพิ่ม-ลด (FR-4.1, TOA #9, #10 และ #21)
ALTER TABLE cost.variation_orders
  ADD COLUMN version integer NOT NULL DEFAULT 1,
  ADD COLUMN loss_amount numeric(18,2) NOT NULL DEFAULT 0 CHECK (loss_amount >= 0),
  ADD COLUMN claim_basis text,
  ADD COLUMN client_reference text,
  ADD COLUMN client_decided_on date,
  ADD COLUMN client_note text,
  DROP CONSTRAINT variation_orders_status_check,
  ADD CONSTRAINT variation_orders_status_check CHECK (status IN ('DRAFT','PENDING_INTERNAL_APPROVAL','RETURNED','REJECTED','SUBMITTED_TO_CLIENT','UNAPPROVED_CLAIM','CLIENT_APPROVED','CLIENT_REJECTED','APPROVED','CANCELLED'));
ALTER TABLE cost.vo_lines ADD COLUMN line_no integer NOT NULL;
CREATE INDEX vo_lines_vo ON cost.vo_lines (vo_id);
COMMENT ON COLUMN cost.variation_orders.loss_amount IS 'ต้นทุนงานแก้ (REWORK) ที่ลง Actual แบบไม่นับ POC เมื่ออนุมัติตาม TOA #10';

-- ---------------------------------------------------------------- QC และความปลอดภัย (FR-6.1)
ALTER TABLE site.inspection_requests
  ADD COLUMN version integer NOT NULL DEFAULT 1,
  ADD COLUMN description text NOT NULL DEFAULT '',
  ADD COLUMN note text NOT NULL DEFAULT '';
CREATE INDEX inspection_requests_contract ON site.inspection_requests (contract_id);
CREATE UNIQUE INDEX ncrs_inspection ON site.ncrs (inspection_id);
ALTER TABLE site.ncrs ADD COLUMN opened_at timestamptz NOT NULL DEFAULT now();

ALTER TABLE site.safety_reports
  ADD COLUMN doc_no text NOT NULL UNIQUE,
  ADD COLUMN location text NOT NULL,
  ADD COLUMN status text NOT NULL DEFAULT 'OPEN' CHECK (status IN ('OPEN','RESOLVED')),
  ADD COLUMN resolved_by uuid REFERENCES iam.users(id),
  ADD COLUMN resolved_at timestamptz,
  ADD COLUMN device_captured_at timestamptz,
  ADD COLUMN monotonic_elapsed_ms bigint,
  ADD COLUMN last_server_offset_ms bigint,
  ADD COLUMN delayed_sync boolean NOT NULL DEFAULT false,
  ADD COLUMN clock_suspect boolean NOT NULL DEFAULT false;
CREATE INDEX safety_reports_date ON site.safety_reports (project_id, report_date);

CREATE TABLE site.photos (
  attachment_id uuid PRIMARY KEY REFERENCES core.attachments(id),
  project_id    uuid NOT NULL REFERENCES project.projects(id),
  inspection_id uuid REFERENCES site.inspection_requests(id),
  safety_id     uuid REFERENCES site.safety_reports(id),
  CHECK (num_nonnulls(inspection_id, safety_id) = 1)
);
CREATE INDEX site_photos_inspection ON site.photos (inspection_id);
CREATE INDEX site_photos_safety ON site.photos (safety_id);

-- ---------------------------------------------------------------- เวลาแรงงานและเครื่องจักร (FR-6.2)
ALTER TABLE site.timesheets
  ADD COLUMN doc_no text NOT NULL UNIQUE,
  ADD COLUMN note text NOT NULL DEFAULT '',
  ADD COLUMN version integer NOT NULL DEFAULT 1,
  DROP CONSTRAINT timesheets_status_check,
  ADD CONSTRAINT timesheets_status_check CHECK (status IN ('DRAFT','PENDING_L1_APPROVAL','RETURNED','REJECTED','APPROVED','CANCELLED'));
CREATE INDEX timesheets_date ON site.timesheets (project_id, work_date);
CREATE INDEX timesheet_lines_worker ON site.timesheet_lines (worker_id);

-- ---------------------------------------------------------------- อุปกรณ์หมุนเวียน (FR-6.2, O2)
ALTER TABLE inventory.equipment_rental_rates
  ADD COLUMN doc_no text NOT NULL UNIQUE,
  ADD COLUMN status text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED')),
  ADD COLUMN created_by uuid NOT NULL REFERENCES iam.users(id),
  ADD COLUMN created_at timestamptz NOT NULL DEFAULT now(),
  ADD COLUMN version integer NOT NULL DEFAULT 1,
  DROP CONSTRAINT equipment_rental_rates_item_id_effective_from_key;
CREATE UNIQUE INDEX equipment_rental_rates_effective ON inventory.equipment_rental_rates (item_id, effective_from) WHERE status = 'APPROVED';
ALTER TABLE inventory.equipment_holdings
  ADD COLUMN book_value numeric(18,2) NOT NULL CHECK (book_value >= 0),
  ADD COLUMN status text NOT NULL DEFAULT 'ON_SITE' CHECK (status IN ('ON_SITE','RETURNING','RETURNED','LOST'));
CREATE INDEX equipment_holdings_project ON inventory.equipment_holdings (project_id, status);
COMMENT ON COLUMN inventory.equipment_holdings.book_value IS 'มูลค่าตามบัญชีของอุปกรณ์ที่อยู่กับโครงการ ไม่เข้าถัง Committed หรือ Uninstalled';
COMMENT ON COLUMN inventory.equipment_holdings.charged_until IS 'คิดค่าเช่าแล้วถึงก่อนวันนี้ เริ่มต้นเท่ากับ on_site_from';
ALTER TABLE inventory.sto_lines ADD COLUMN holding_id uuid REFERENCES inventory.equipment_holdings(id);
ALTER TABLE inventory.stock_transfer_orders ADD COLUMN planned_return_on date;
CREATE TABLE inventory.equipment_charges (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id    uuid NOT NULL REFERENCES project.projects(id),
  holding_id    uuid NOT NULL REFERENCES inventory.equipment_holdings(id),
  charged_from  date NOT NULL,
  charged_until date NOT NULL,
  days          integer NOT NULL,
  qty           numeric(18,4) NOT NULL,
  rate_per_day  numeric(18,4) NOT NULL,
  amount        numeric(18,2) NOT NULL,
  created_at    timestamptz NOT NULL DEFAULT now(),
  CHECK (charged_until > charged_from AND abs(days) = charged_until - charged_from)
);
CREATE INDEX equipment_charges_holding ON inventory.equipment_charges (holding_id);
COMMENT ON TABLE inventory.equipment_charges IS 'ค่าเช่าภายในที่ลง Actual แล้ว ไม่นับวันที่ charged_until จำนวนวันติดลบคือการคืนค่าเช่าที่คิดเกินวันคืนจริง';
ALTER TABLE inventory.equipment_losses
  ADD COLUMN doc_no text NOT NULL UNIQUE,
  ADD COLUMN project_id uuid NOT NULL REFERENCES project.projects(id),
  ADD COLUMN found_on date NOT NULL,
  ADD COLUMN reason text NOT NULL,
  ADD COLUMN version integer NOT NULL DEFAULT 1,
  DROP CONSTRAINT equipment_losses_amount_check,
  ADD CONSTRAINT equipment_losses_amount_check CHECK (amount >= 0);
CREATE INDEX equipment_losses_holding ON inventory.equipment_losses (holding_id);

-- ---------------------------------------------------------------- สิทธิ์ที่ SRS 4.1 ไม่ได้แยกคอลัมน์ไว้
INSERT INTO iam.role_permissions (role_code, resource, action)
SELECT role_code, resource, unnest(actions) FROM (VALUES
  ('QC_ENGINEER', 'inspection', ARRAY['CREATE','READ','UPDATE']),
  ('PM', 'inspection', ARRAY['READ','APPROVE']),
  ('SITE_ENGINEER', 'inspection', ARRAY['READ']), ('FOREMAN', 'inspection', ARRAY['READ']),
  ('SAFETY_OFFICER', 'safety', ARRAY['CREATE','READ','UPDATE']),
  ('PM', 'safety', ARRAY['READ']), ('SITE_ENGINEER', 'safety', ARRAY['READ']), ('FOREMAN', 'safety', ARRAY['READ']),
  ('QC_ENGINEER', 'safety', ARRAY['READ']), ('SITE_ADMIN', 'safety', ARRAY['READ']),
  ('FOREMAN', 'timesheet', ARRAY['CREATE','READ','UPDATE']), ('SITE_ENGINEER', 'timesheet', ARRAY['CREATE','READ','UPDATE']),
  ('PM', 'timesheet', ARRAY['READ','APPROVE']),
  ('SITE_ENGINEER', 'equipment', ARRAY['CREATE','READ','UPDATE']), ('FOREMAN', 'equipment', ARRAY['CREATE','READ','UPDATE']),
  ('SITE_STORE', 'equipment', ARRAY['CREATE','READ','UPDATE']), ('PM', 'equipment', ARRAY['CREATE','READ','UPDATE','APPROVE']),
  ('QC_ENGINEER', 'equipment', ARRAY['CREATE','READ']), ('WAREHOUSE_OFFICER', 'equipment', ARRAY['CREATE','READ','UPDATE']),
  ('WAREHOUSE_MANAGER', 'equipment', ARRAY['CREATE','READ','UPDATE','APPROVE']),
  ('WAREHOUSE_MANAGER', 'rental_rate', ARRAY['CREATE','READ','UPDATE']), ('MD', 'rental_rate', ARRAY['READ','APPROVE'])
) AS p(role_code, resource, actions);
INSERT INTO iam.role_permissions (role_code, resource, action)
SELECT role_code, resource, 'READ' FROM
  unnest(ARRAY['MD','CFO','SENIOR_PM','QS_MANAGER','SENIOR_QS','COST_CONTROL_MANAGER','SENIOR_COST_ENGINEER','ACCOUNTING_MANAGER','SENIOR_ACCOUNTANT','INTERNAL_AUDIT']) AS role_code,
  unnest(ARRAY['inspection','safety','timesheet','equipment','rental_rate']) AS resource
ON CONFLICT DO NOTHING;
-- ผู้ทำใบคืนเงินประกันคือ Senior QS และบัญชี ผู้อนุมัติตาม TOA #12 ไม่มีสิทธิ์สร้าง
INSERT INTO iam.role_permissions (role_code, resource, action)
SELECT role_code, 'retention', action FROM iam.role_permissions WHERE resource = 'subcon_ipc' AND action = 'READ' AND role_code NOT IN ('SITE_ENGINEER','FOREMAN')
UNION ALL SELECT r, 'retention', a FROM unnest(ARRAY['SENIOR_QS','SENIOR_ACCOUNTANT']) AS r, unnest(ARRAY['CREATE','UPDATE']) AS a;

-- ---------------------------------------------------------------- Row-Level Security ของตารางใหม่
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['subcon.retention_releases','site.photos','inventory.equipment_charges','inventory.equipment_losses'] LOOP
    EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY project_scope ON %s USING (iam.can_see_project(project_id))', t);
  END LOOP;
END $$;
GRANT SELECT, INSERT, UPDATE, DELETE ON subcon.contract_revisions, subcon.contract_commitments, site.photos, inventory.equipment_charges TO ecms_app;
-- +goose StatementEnd

-- +goose Down
DELETE FROM iam.role_permissions WHERE resource IN ('inspection','safety','timesheet','equipment','rental_rate','retention');
DROP POLICY project_scope ON inventory.equipment_losses;
DROP POLICY project_scope ON subcon.retention_releases;
ALTER TABLE inventory.equipment_losses DISABLE ROW LEVEL SECURITY;
ALTER TABLE subcon.retention_releases DISABLE ROW LEVEL SECURITY;
DROP INDEX inventory.equipment_losses_holding;
ALTER TABLE inventory.equipment_losses DROP COLUMN doc_no, DROP COLUMN project_id, DROP COLUMN found_on, DROP COLUMN reason, DROP COLUMN version,
  DROP CONSTRAINT equipment_losses_amount_check, ADD CONSTRAINT equipment_losses_amount_check CHECK (amount > 0);
DROP TABLE inventory.equipment_charges;
ALTER TABLE inventory.stock_transfer_orders DROP COLUMN planned_return_on;
ALTER TABLE inventory.sto_lines DROP COLUMN holding_id;
DROP INDEX inventory.equipment_holdings_project;
ALTER TABLE inventory.equipment_holdings DROP COLUMN book_value, DROP COLUMN status;
DROP INDEX inventory.equipment_rental_rates_effective;
ALTER TABLE inventory.equipment_rental_rates DROP COLUMN doc_no, DROP COLUMN status, DROP COLUMN created_by, DROP COLUMN created_at, DROP COLUMN version, ADD UNIQUE (item_id, effective_from);
DROP INDEX site.timesheets_date, site.timesheet_lines_worker;
ALTER TABLE site.timesheets DROP COLUMN doc_no, DROP COLUMN note, DROP COLUMN version, DROP CONSTRAINT timesheets_status_check,
  ADD CONSTRAINT timesheets_status_check CHECK (status IN ('DRAFT','PENDING_L1_APPROVAL','RETURNED','APPROVED'));
DROP TABLE site.photos;
DROP INDEX site.safety_reports_date;
ALTER TABLE site.safety_reports DROP COLUMN doc_no, DROP COLUMN location, DROP COLUMN status, DROP COLUMN resolved_by, DROP COLUMN resolved_at, DROP COLUMN device_captured_at,
  DROP COLUMN monotonic_elapsed_ms, DROP COLUMN last_server_offset_ms, DROP COLUMN delayed_sync, DROP COLUMN clock_suspect;
DROP INDEX site.ncrs_inspection, site.inspection_requests_contract;
ALTER TABLE site.ncrs DROP COLUMN opened_at;
ALTER TABLE site.inspection_requests DROP COLUMN version, DROP COLUMN description, DROP COLUMN note;
DROP INDEX cost.vo_lines_vo;
ALTER TABLE cost.vo_lines DROP COLUMN line_no;
ALTER TABLE cost.variation_orders DROP COLUMN version, DROP COLUMN loss_amount, DROP COLUMN claim_basis, DROP COLUMN client_reference, DROP COLUMN client_decided_on, DROP COLUMN client_note,
  DROP CONSTRAINT variation_orders_status_check, ADD CONSTRAINT variation_orders_status_check
  CHECK (status IN ('DRAFT','PENDING_INTERNAL_APPROVAL','RETURNED','REJECTED','SUBMITTED_TO_CLIENT','UNAPPROVED_CLAIM','CLIENT_APPROVED','CLIENT_REJECTED'));
COMMENT ON COLUMN finance.ap_invoices.net_amount IS NULL;
ALTER TABLE finance.ap_invoices DROP CONSTRAINT ap_invoices_source_check, DROP COLUMN retention_release_id, ADD CONSTRAINT ap_invoices_check CHECK ((po_id IS NULL) <> (ipc_id IS NULL));
DROP INDEX subcon.retention_releases_contract;
ALTER TABLE subcon.retention_releases DROP COLUMN project_id, DROP COLUMN note, DROP COLUMN version;
ALTER TABLE subcon.ipc_lines DROP COLUMN cumulative_pct;
DROP INDEX subcon.ipcs_one_open, subcon.ipcs_inspection_once;
ALTER TABLE subcon.ipcs DROP COLUMN version, DROP COLUMN note, DROP CONSTRAINT ipcs_status_check, DROP CONSTRAINT ipcs_inspection_check,
  ADD CONSTRAINT ipcs_status_check CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','CERTIFIED','POSTED_TO_AP')),
  ADD CONSTRAINT ipcs_check1 CHECK (status IN ('DRAFT','RETURNED') OR inspection_id IS NOT NULL);
DROP TABLE subcon.contract_revisions, subcon.contract_commitments;
DROP INDEX subcon.contract_lines_contract;
ALTER TABLE subcon.contract_lines DROP COLUMN line_no;
ALTER TABLE subcon.contracts DROP CONSTRAINT contracts_rates_check, DROP CONSTRAINT contracts_warranty_check, DROP COLUMN revision, DROP COLUMN close_reason;
