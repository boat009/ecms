-- +goose Up
-- +goose StatementBegin
CREATE EXTENSION IF NOT EXISTS btree_gist;

CREATE SCHEMA iam;
CREATE SCHEMA core;
CREATE SCHEMA project;
CREATE SCHEMA cost;
CREATE SCHEMA procurement;
CREATE SCHEMA inventory;
CREATE SCHEMA subcon;
CREATE SCHEMA site;
CREATE SCHEMA finance;
CREATE SCHEMA integration;

COMMENT ON SCHEMA iam IS 'ผู้ใช้ บทบาท สิทธิ์ และการมอบอำนาจ';
COMMENT ON SCHEMA core IS 'กลไกอนุมัติ พารามิเตอร์ audit log ไฟล์แนบ และคิวงาน';
COMMENT ON SCHEMA project IS 'โครงการ สัญญาลูกค้า และแผนงาน';
COMMENT ON SCHEMA cost IS 'BOQ งบประมาณ EAC และ VO';
COMMENT ON SCHEMA procurement IS 'คู่ค้า ใบขอซื้อ ใบสั่งซื้อ และการรับของ';
COMMENT ON SCHEMA inventory IS 'สินค้า คลัง การเบิกโอน และอุปกรณ์หมุนเวียน';
COMMENT ON SCHEMA subcon IS 'สัญญาผู้รับเหมาช่วงและการเบิกงวด';
COMMENT ON SCHEMA site IS 'QC ความปลอดภัย และเวลาแรงงาน';
COMMENT ON SCHEMA finance IS 'เจ้าหนี้ ลูกหนี้ เงินสดย่อย งวดบัญชี และการรับรู้รายได้';
COMMENT ON SCHEMA integration IS 'การเชื่อมต่อ ERP ธนาคาร HR และ e-Tax';

-- ---------------------------------------------------------------- iam
CREATE TABLE iam.users (
  id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  employee_id      text UNIQUE,
  email            text NOT NULL,
  display_name     text NOT NULL,
  oidc_subject     text UNIQUE,
  status           text NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE','SUSPENDED','TERMINATED')),
  is_system        boolean NOT NULL DEFAULT false,
  holds_bank_token boolean NOT NULL DEFAULT false,
  terminated_at    timestamptz,
  created_at       timestamptz NOT NULL DEFAULT now(),
  updated_at       timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX users_email_key ON iam.users (lower(email));
COMMENT ON COLUMN iam.users.is_system IS 'ผู้ใช้ SYSTEM สำหรับเอกสารที่ระบบสร้างเอง เช่น PR จาก Min/Max';
COMMENT ON COLUMN iam.users.holds_bank_token IS 'SOD-09: ผู้ถือ token ธนาคารห้ามอนุมัติบัญชี vendor หรือ export ไฟล์จ่ายเงิน';

CREATE TABLE iam.roles (
  code          text PRIMARY KEY,
  name_th       text NOT NULL,
  tier          text NOT NULL CHECK (tier IN ('MAKER','L1','L2','L3','L4','READ','SYSTEM')),
  function_line text NOT NULL CHECK (function_line IN ('EXECUTIVE','OPERATIONS','WAREHOUSE','PROCUREMENT','COST','FINANCE','HR','AUDIT','IT')),
  all_projects  boolean NOT NULL,
  requires_mfa  boolean NOT NULL,
  hides_cost    boolean NOT NULL,
  fallback_role text REFERENCES iam.roles(code)
);
COMMENT ON COLUMN iam.roles.fallback_role IS 'บทบาทระดับถัดไปเมื่อไม่มีผู้อนุมัติทดแทนระดับเดียวกัน (SRS 6.2 ข้อ 1)';
COMMENT ON COLUMN iam.roles.hides_cost IS 'ซ่อนราคาต่อหน่วยและมูลค่ารวม (SRS 2.2)';

CREATE TABLE iam.user_roles (
  user_id    uuid NOT NULL REFERENCES iam.users(id),
  role_code  text NOT NULL REFERENCES iam.roles(code),
  is_primary boolean NOT NULL DEFAULT false,
  granted_by uuid REFERENCES iam.users(id),
  granted_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, role_code)
);
CREATE UNIQUE INDEX user_roles_one_primary ON iam.user_roles (role_code) WHERE is_primary;
COMMENT ON COLUMN iam.user_roles.is_primary IS 'ผู้อนุมัติหลักของบทบาทที่ดูทั้งบริษัท ส่วน PM และ Senior PM ดูจากโครงการ';

CREATE TABLE iam.role_permissions (
  role_code text NOT NULL REFERENCES iam.roles(code),
  resource  text NOT NULL,
  action    text NOT NULL CHECK (action IN ('CREATE','READ','UPDATE','VOID','APPROVE')),
  PRIMARY KEY (role_code, resource, action)
);

CREATE TABLE iam.approver_alternates (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  role_code    text NOT NULL REFERENCES iam.roles(code),
  user_id      uuid NOT NULL REFERENCES iam.users(id),
  alternate_id uuid NOT NULL REFERENCES iam.users(id),
  priority     smallint NOT NULL DEFAULT 1,
  CHECK (user_id <> alternate_id),
  UNIQUE (role_code, user_id, alternate_id)
);

CREATE TABLE iam.delegations (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  role_code   text NOT NULL REFERENCES iam.roles(code),
  from_user   uuid NOT NULL REFERENCES iam.users(id),
  to_user     uuid NOT NULL REFERENCES iam.users(id),
  valid_from  timestamptz NOT NULL,
  valid_until timestamptz NOT NULL,
  reason      text NOT NULL,
  revoked_at  timestamptz,
  created_by  uuid NOT NULL REFERENCES iam.users(id),
  created_at  timestamptz NOT NULL DEFAULT now(),
  CHECK (from_user <> to_user),
  CHECK (valid_until > valid_from)
);

CREATE TABLE iam.sessions (
  token_hash   bytea PRIMARY KEY,
  user_id      uuid NOT NULL REFERENCES iam.users(id),
  client       text NOT NULL CHECK (client IN ('WEB','MOBILE')),
  mfa          boolean NOT NULL,
  created_at   timestamptz NOT NULL DEFAULT now(),
  last_seen_at timestamptz NOT NULL DEFAULT now(),
  expires_at   timestamptz NOT NULL,
  revoked_at   timestamptz
);
CREATE INDEX sessions_user ON iam.sessions (user_id) WHERE revoked_at IS NULL;

CREATE TABLE iam.access_reviews (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  quarter     text NOT NULL,
  user_id     uuid NOT NULL REFERENCES iam.users(id),
  role_code   text NOT NULL REFERENCES iam.roles(code),
  decision    text CHECK (decision IN ('KEEP','REVOKE')),
  reviewed_by uuid REFERENCES iam.users(id),
  reviewed_at timestamptz,
  UNIQUE (quarter, user_id, role_code)
);

-- ---------------------------------------------------------------- core
CREATE TABLE core.document_sequences (
  prefix  text NOT NULL,
  year    integer NOT NULL,
  last_no integer NOT NULL DEFAULT 0,
  PRIMARY KEY (prefix, year)
);

CREATE TABLE core.system_control_parameters (
  key         text PRIMARY KEY,
  value       jsonb NOT NULL,
  description text NOT NULL,
  updated_by  uuid REFERENCES iam.users(id),
  approved_by uuid REFERENCES iam.users(id),
  updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE core.parameter_changes (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  parameter_key text NOT NULL REFERENCES core.system_control_parameters(key),
  old_value     jsonb NOT NULL,
  new_value     jsonb NOT NULL,
  reason        text NOT NULL,
  status        text NOT NULL DEFAULT 'PENDING_APPROVAL' CHECK (status IN ('PENDING_APPROVAL','APPROVED','REJECTED')),
  created_by    uuid NOT NULL REFERENCES iam.users(id),
  created_at    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE core.toa_versions (
  id             integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  name           text NOT NULL,
  effective_from date NOT NULL,
  status         text NOT NULL CHECK (status IN ('DRAFT','ACTIVE','RETIRED')),
  approved_by    uuid REFERENCES iam.users(id),
  created_at     timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX toa_versions_one_active ON core.toa_versions (status) WHERE status = 'ACTIVE';

CREATE TABLE core.toa_rules (
  id           integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  version_id   integer NOT NULL REFERENCES core.toa_versions(id),
  code         text NOT NULL,
  doc_type     text NOT NULL,
  variant      text NOT NULL,
  amount_over  numeric(18,2),
  amount_up_to numeric(18,2),
  mode         text NOT NULL CHECK (mode IN ('SEQUENTIAL','PARALLEL','HYBRID')),
  description  text NOT NULL,
  EXCLUDE USING gist (
    version_id WITH =, doc_type WITH =, variant WITH =,
    numrange(amount_over, amount_up_to, '(]') WITH &&
  )
);
COMMENT ON TABLE core.toa_rules IS 'SRS หมวด 5: ช่วงวงเงินห้ามซ้อนกัน บังคับด้วย exclusion constraint';

CREATE TABLE core.toa_rule_slots (
  rule_id      integer NOT NULL REFERENCES core.toa_rules(id),
  step_no      smallint NOT NULL,
  role_code    text NOT NULL REFERENCES iam.roles(code),
  project_side text NOT NULL DEFAULT 'SOURCE' CHECK (project_side IN ('SOURCE','DESTINATION')),
  PRIMARY KEY (rule_id, step_no, role_code, project_side)
);

CREATE TABLE core.approval_requests (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  doc_type     text NOT NULL,
  doc_id       uuid NOT NULL,
  doc_no       text NOT NULL,
  round        integer NOT NULL,
  title        text NOT NULL,
  project_id   uuid,
  amount       numeric(18,2) NOT NULL,
  routed_amount numeric(18,2) NOT NULL,
  rule_id      integer NOT NULL REFERENCES core.toa_rules(id),
  tags         text[] NOT NULL DEFAULT '{}',
  status       text NOT NULL DEFAULT 'PENDING' CHECK (status IN ('PENDING','APPROVED','REJECTED','RETURNED','SUPERSEDED')),
  current_step smallint NOT NULL DEFAULT 1,
  created_by   uuid NOT NULL REFERENCES iam.users(id),
  submitted_at timestamptz NOT NULL DEFAULT now(),
  completed_at timestamptz,
  UNIQUE (doc_type, doc_id, round)
);
CREATE UNIQUE INDEX approval_requests_one_open ON core.approval_requests (doc_type, doc_id) WHERE status = 'PENDING';
COMMENT ON COLUMN core.approval_requests.routed_amount IS 'ยอดที่ใช้เลือกเส้นทาง สูงกว่า amount เมื่อกฎ Anti-Splitting รวมเอกสารก่อนหน้า';

CREATE TABLE core.approval_slots (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  request_id    uuid NOT NULL REFERENCES core.approval_requests(id),
  step_no       smallint NOT NULL,
  role_code     text NOT NULL REFERENCES iam.roles(code),
  assigned_to   uuid NOT NULL REFERENCES iam.users(id),
  route_reason  text NOT NULL DEFAULT 'PRIMARY' CHECK (route_reason IN ('PRIMARY','ALTERNATE','NEXT_LEVEL','SLA_ESCALATED')),
  status        text NOT NULL DEFAULT 'WAITING' CHECK (status IN ('WAITING','APPROVED','REJECTED','RETURNED','CANCELLED')),
  decided_by    uuid REFERENCES iam.users(id),
  delegation_id uuid REFERENCES iam.delegations(id),
  comment       text,
  activated_at  timestamptz,
  reminded_at   timestamptz,
  decided_at    timestamptz,
  UNIQUE (request_id, assigned_to),
  UNIQUE (request_id, decided_by),
  CHECK ((decided_by IS NULL) = (decided_at IS NULL))
);
CREATE INDEX approval_slots_inbox ON core.approval_slots (assigned_to) WHERE status = 'WAITING';

CREATE TABLE core.control_exceptions (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  exception_type text NOT NULL,
  doc_type      text NOT NULL,
  doc_id        uuid NOT NULL,
  project_id    uuid,
  reviewer_role text NOT NULL REFERENCES iam.roles(code),
  detail        jsonb NOT NULL,
  raised_by     uuid NOT NULL REFERENCES iam.users(id),
  raised_at     timestamptz NOT NULL DEFAULT now(),
  reviewed_by   uuid REFERENCES iam.users(id),
  reviewed_at   timestamptz,
  review_note   text
);
COMMENT ON TABLE core.control_exceptions IS 'Exception Log: SOD-02 คลัง HQ คนเดียว, Anti-Splitting, เกินงบจากค่าขนส่ง และ MD สร้างเอกสารเอง';

CREATE TABLE core.audit_log (
  seq         bigint PRIMARY KEY,
  occurred_at timestamptz NOT NULL,
  actor_id    uuid NOT NULL REFERENCES iam.users(id),
  action      text NOT NULL,
  entity_type text NOT NULL,
  entity_id   text NOT NULL,
  detail      jsonb NOT NULL,
  request_id  text,
  prev_hash   bytea NOT NULL,
  hash        bytea NOT NULL
);
CREATE INDEX audit_log_entity ON core.audit_log (entity_type, entity_id);
COMMENT ON TABLE core.audit_log IS 'NFR-3.1: append-only และต่อ hash chain แล้วส่งออก object storage แบบ WORM ทุกวัน';

CREATE TABLE core.attachments (
  id                 uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  entity_type        text NOT NULL,
  entity_id          uuid NOT NULL,
  project_id         uuid,
  object_key         text NOT NULL UNIQUE,
  file_name          text NOT NULL,
  content_type       text NOT NULL,
  size_bytes         bigint NOT NULL CHECK (size_bytes > 0),
  sha256             bytea NOT NULL,
  source             text NOT NULL CHECK (source IN ('IN_APP_CAMERA','ATTACHED_FROM_FILE')),
  latitude           numeric(9,6),
  longitude          numeric(9,6),
  device_captured_at timestamptz,
  monotonic_elapsed_ms bigint,
  last_server_offset_ms bigint,
  server_synced_at   timestamptz NOT NULL DEFAULT now(),
  delayed_sync       boolean NOT NULL DEFAULT false,
  is_financial_evidence boolean NOT NULL,
  retain_until       date,
  uploaded_by        uuid NOT NULL REFERENCES iam.users(id)
);
CREATE INDEX attachments_entity ON core.attachments (entity_type, entity_id);

CREATE TABLE core.notifications (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id    uuid NOT NULL REFERENCES iam.users(id),
  kind       text NOT NULL,
  title      text NOT NULL,
  link       text,
  created_at timestamptz NOT NULL DEFAULT now(),
  read_at    timestamptz
);
CREATE INDEX notifications_unread ON core.notifications (user_id, created_at DESC) WHERE read_at IS NULL;

CREATE TABLE core.jobs (
  id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  kind         text NOT NULL,
  payload      jsonb NOT NULL DEFAULT '{}',
  dedupe_key   text UNIQUE,
  run_at       timestamptz NOT NULL DEFAULT now(),
  attempts     integer NOT NULL DEFAULT 0,
  max_attempts integer NOT NULL DEFAULT 5,
  status       text NOT NULL DEFAULT 'READY' CHECK (status IN ('READY','DONE','DEAD')),
  last_error   text,
  created_at   timestamptz NOT NULL DEFAULT now(),
  finished_at  timestamptz
);
CREATE INDEX jobs_ready ON core.jobs (run_at) WHERE status = 'READY';

CREATE TABLE core.idempotency_keys (
  user_id       uuid NOT NULL REFERENCES iam.users(id),
  key           text NOT NULL,
  request_hash  bytea NOT NULL,
  resource_id   uuid,
  created_at    timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, key)
);
-- +goose StatementEnd

-- +goose Down
DROP SCHEMA integration, finance, site, subcon, inventory, procurement, cost, project, core, iam CASCADE;
