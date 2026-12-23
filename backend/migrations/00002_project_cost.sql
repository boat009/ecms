-- +goose Up
-- +goose StatementBegin
CREATE TABLE project.wbs_codes (
  id        uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  code      text NOT NULL UNIQUE,
  name_th   text NOT NULL,
  parent_id uuid REFERENCES project.wbs_codes(id),
  is_active boolean NOT NULL DEFAULT true
);
COMMENT ON TABLE project.wbs_codes IS 'A-1: รหัสต้นทุนมาตรฐานชุดเดียวทั้งบริษัท';

CREATE TABLE project.projects (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  code         text NOT NULL UNIQUE,
  name         text NOT NULL,
  client_name  text NOT NULL,
  status       text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','READY_TO_ASSIGN','ACTIVE','ON_HOLD','CLOSED')),
  pm_id        uuid REFERENCES iam.users(id),
  senior_pm_id uuid REFERENCES iam.users(id),
  start_date   date,
  end_date     date,
  closed_at    timestamptz,
  created_by   uuid NOT NULL REFERENCES iam.users(id),
  created_at   timestamptz NOT NULL DEFAULT now(),
  version      integer NOT NULL DEFAULT 1
);

CREATE TABLE project.project_members (
  project_id uuid NOT NULL REFERENCES project.projects(id),
  user_id    uuid NOT NULL REFERENCES iam.users(id),
  role_code  text NOT NULL REFERENCES iam.roles(code),
  added_by   uuid NOT NULL REFERENCES iam.users(id),
  added_at   timestamptz NOT NULL DEFAULT now(),
  removed_at timestamptz,
  PRIMARY KEY (project_id, user_id, role_code)
);
CREATE INDEX project_members_user ON project.project_members (user_id) WHERE removed_at IS NULL;

CREATE TABLE project.client_contracts (
  id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id       uuid NOT NULL UNIQUE REFERENCES project.projects(id),
  contract_no      text NOT NULL UNIQUE,
  client_tax_id    text CHECK (client_tax_id ~ '^[0-9]{13}$'),
  original_value   numeric(18,2) NOT NULL CHECK (original_value > 0),
  approved_vo_value numeric(18,2) NOT NULL DEFAULT 0,
  advance_pct      numeric(5,2) NOT NULL DEFAULT 0 CHECK (advance_pct BETWEEN 0 AND 100),
  retention_pct    numeric(5,2) NOT NULL DEFAULT 0 CHECK (retention_pct BETWEEN 0 AND 100),
  delivery_date    date NOT NULL,
  status           text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED_LOCKED')),
  created_by       uuid NOT NULL REFERENCES iam.users(id),
  created_at       timestamptz NOT NULL DEFAULT now(),
  version          integer NOT NULL DEFAULT 1
);

CREATE TABLE project.payment_milestones (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  contract_id uuid NOT NULL REFERENCES project.client_contracts(id),
  seq         integer NOT NULL,
  description text NOT NULL,
  pct         numeric(7,4) NOT NULL CHECK (pct > 0),
  due_date    date,
  UNIQUE (contract_id, seq)
);

CREATE TABLE project.guarantees (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  contract_id uuid NOT NULL REFERENCES project.client_contracts(id),
  kind        text NOT NULL CHECK (kind IN ('ADVANCE','PERFORMANCE','RETENTION','BID')),
  bank_name   text NOT NULL,
  reference_no text NOT NULL,
  amount      numeric(18,2) NOT NULL CHECK (amount > 0),
  expires_on  date NOT NULL,
  released_on date
);

CREATE TABLE project.schedule_baselines (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id  uuid NOT NULL REFERENCES project.projects(id),
  revision    integer NOT NULL,
  reason      text NOT NULL,
  affects_delivery boolean NOT NULL DEFAULT false,
  status      text NOT NULL CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','ACTIVE','SUPERSEDED')),
  created_by  uuid NOT NULL REFERENCES iam.users(id),
  created_at  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (project_id, revision)
);
CREATE UNIQUE INDEX schedule_baselines_one_active ON project.schedule_baselines (project_id) WHERE status = 'ACTIVE';

CREATE TABLE project.schedule_tasks (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id     uuid NOT NULL REFERENCES project.projects(id),
  wbs_id         uuid NOT NULL REFERENCES project.wbs_codes(id),
  name           text NOT NULL,
  weight_pct     numeric(7,4) NOT NULL CHECK (weight_pct >= 0),
  physical_pct   numeric(5,2) NOT NULL DEFAULT 0 CHECK (physical_pct BETWEEN 0 AND 100),
  actual_start   date,
  actual_finish  date
);
CREATE INDEX schedule_tasks_project ON project.schedule_tasks (project_id);

CREATE TABLE project.baseline_tasks (
  baseline_id   uuid NOT NULL REFERENCES project.schedule_baselines(id),
  task_id       uuid NOT NULL REFERENCES project.schedule_tasks(id),
  planned_start date NOT NULL,
  planned_finish date NOT NULL,
  is_critical   boolean NOT NULL DEFAULT false,
  PRIMARY KEY (baseline_id, task_id),
  CHECK (planned_finish >= planned_start)
);

CREATE TABLE project.task_dependencies (
  predecessor_id uuid NOT NULL REFERENCES project.schedule_tasks(id),
  successor_id   uuid NOT NULL REFERENCES project.schedule_tasks(id),
  kind           text NOT NULL DEFAULT 'FS' CHECK (kind IN ('FS','SS','FF','SF')),
  lag_days       integer NOT NULL DEFAULT 0,
  PRIMARY KEY (predecessor_id, successor_id),
  CHECK (predecessor_id <> successor_id)
);

CREATE TABLE project.daily_reports (
  id          uuid PRIMARY KEY,
  project_id  uuid NOT NULL REFERENCES project.projects(id),
  report_date date NOT NULL,
  weather     text,
  note        text,
  status      text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_L1_APPROVAL','RETURNED','APPROVED')),
  delayed_sync boolean NOT NULL DEFAULT false,
  created_by  uuid NOT NULL REFERENCES iam.users(id),
  created_at  timestamptz NOT NULL DEFAULT now()
);
COMMENT ON COLUMN project.daily_reports.id IS 'แอปมือถือสร้าง id เอง เพื่อให้ sync ซ้ำแล้วไม่เกิดรายการซ้ำ';

CREATE TABLE project.progress_entries (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  report_id     uuid NOT NULL REFERENCES project.daily_reports(id),
  task_id       uuid NOT NULL REFERENCES project.schedule_tasks(id),
  previous_pct  numeric(5,2) NOT NULL,
  new_pct       numeric(5,2) NOT NULL CHECK (new_pct BETWEEN 0 AND 100),
  reason        text,
  UNIQUE (report_id, task_id),
  CHECK (new_pct >= previous_pct OR reason IS NOT NULL)
);

-- ---------------------------------------------------------------- cost
CREATE TABLE cost.boqs (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id  uuid NOT NULL REFERENCES project.projects(id),
  revision    integer NOT NULL DEFAULT 1,
  status      text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED_LOCKED')),
  over_price_reason text,
  created_by  uuid NOT NULL REFERENCES iam.users(id),
  created_at  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (project_id, revision)
);

CREATE TABLE cost.boq_lines (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  boq_id         uuid NOT NULL REFERENCES cost.boqs(id),
  wbs_id         uuid NOT NULL REFERENCES project.wbs_codes(id),
  item_id        uuid,
  description    text NOT NULL,
  unit           text NOT NULL,
  qty            numeric(18,4) NOT NULL CHECK (qty > 0),
  selling_amount numeric(18,2) NOT NULL CHECK (selling_amount >= 0),
  control_amount numeric(18,2) NOT NULL CHECK (control_amount >= 0)
);
CREATE INDEX boq_lines_boq ON cost.boq_lines (boq_id);

CREATE TABLE cost.project_budgets (
  project_id     uuid NOT NULL REFERENCES project.projects(id),
  wbs_id         uuid NOT NULL REFERENCES project.wbs_codes(id),
  control_budget numeric(18,2) NOT NULL CHECK (control_budget >= 0),
  committed      numeric(18,2) NOT NULL DEFAULT 0 CHECK (committed >= 0),
  uninstalled    numeric(18,2) NOT NULL DEFAULT 0 CHECK (uninstalled >= 0),
  actual         numeric(18,2) NOT NULL DEFAULT 0,
  PRIMARY KEY (project_id, wbs_id)
);
COMMENT ON TABLE cost.project_budgets IS 'ยอดรวม 3 ถังต่อ WBS ล็อกแถวนี้ก่อนตัดงบ และแก้พร้อม budget_ledger เสมอ';

CREATE TABLE cost.budget_ledger (
  id                bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  project_id        uuid NOT NULL,
  wbs_id            uuid NOT NULL,
  event             text NOT NULL,
  source_type       text NOT NULL,
  source_id         uuid NOT NULL,
  delta_control     numeric(18,2) NOT NULL DEFAULT 0,
  delta_committed   numeric(18,2) NOT NULL DEFAULT 0,
  delta_uninstalled numeric(18,2) NOT NULL DEFAULT 0,
  delta_actual      numeric(18,2) NOT NULL DEFAULT 0,
  exclude_from_poc  boolean NOT NULL DEFAULT false,
  document_date     date NOT NULL,
  posting_date      date NOT NULL,
  created_by        uuid NOT NULL REFERENCES iam.users(id),
  created_at        timestamptz NOT NULL DEFAULT now(),
  FOREIGN KEY (project_id, wbs_id) REFERENCES cost.project_budgets(project_id, wbs_id)
);
CREATE INDEX budget_ledger_wbs ON cost.budget_ledger (project_id, wbs_id, posting_date);
CREATE UNIQUE INDEX budget_ledger_once ON cost.budget_ledger (source_type, source_id, event, wbs_id, project_id);

CREATE TABLE cost.budget_transfers (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  doc_no          text NOT NULL UNIQUE,
  from_project_id uuid NOT NULL REFERENCES project.projects(id),
  from_wbs_id     uuid NOT NULL REFERENCES project.wbs_codes(id),
  to_project_id   uuid NOT NULL REFERENCES project.projects(id),
  to_wbs_id       uuid NOT NULL REFERENCES project.wbs_codes(id),
  amount          numeric(18,2) NOT NULL CHECK (amount > 0),
  reason          text NOT NULL,
  status          text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED')),
  created_by      uuid NOT NULL REFERENCES iam.users(id),
  created_at      timestamptz NOT NULL DEFAULT now(),
  CHECK ((from_project_id, from_wbs_id) <> (to_project_id, to_wbs_id))
);

CREATE TABLE cost.variation_orders (
  id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  doc_no            text NOT NULL UNIQUE,
  project_id        uuid NOT NULL REFERENCES project.projects(id),
  kind              text NOT NULL CHECK (kind IN ('ADDITION','OMISSION','REWORK')),
  selling_amount    numeric(18,2) NOT NULL,
  delivery_days     integer NOT NULL DEFAULT 0,
  exclude_from_poc  boolean NOT NULL DEFAULT false,
  variable_consideration_estimate numeric(18,2) CHECK (variable_consideration_estimate >= 0),
  estimate_approved boolean NOT NULL DEFAULT false,
  reason            text NOT NULL,
  status            text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_INTERNAL_APPROVAL','RETURNED','REJECTED','SUBMITTED_TO_CLIENT','UNAPPROVED_CLAIM','CLIENT_APPROVED','CLIENT_REJECTED')),
  created_by        uuid NOT NULL REFERENCES iam.users(id),
  created_at        timestamptz NOT NULL DEFAULT now(),
  CHECK (kind <> 'OMISSION' OR selling_amount <= 0)
);

CREATE TABLE cost.vo_lines (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  vo_id         uuid NOT NULL REFERENCES cost.variation_orders(id),
  wbs_id        uuid NOT NULL REFERENCES project.wbs_codes(id),
  description   text NOT NULL,
  selling_delta numeric(18,2) NOT NULL,
  control_delta numeric(18,2) NOT NULL
);

CREATE TABLE cost.eac_reviews (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id  uuid NOT NULL REFERENCES project.projects(id),
  period      date NOT NULL CHECK (extract(day FROM period) = 1),
  status      text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED')),
  created_by  uuid NOT NULL REFERENCES iam.users(id),
  created_at  timestamptz NOT NULL DEFAULT now(),
  UNIQUE (project_id, period)
);

CREATE TABLE cost.eac_lines (
  eac_id      uuid NOT NULL REFERENCES cost.eac_reviews(id),
  wbs_id      uuid NOT NULL REFERENCES project.wbs_codes(id),
  actual_to_date numeric(18,2) NOT NULL,
  estimate_to_complete numeric(18,2) NOT NULL CHECK (estimate_to_complete >= 0),
  note        text,
  PRIMARY KEY (eac_id, wbs_id)
);

CREATE TABLE cost.hq_inventory_budgets (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  year       integer NOT NULL UNIQUE,
  amount     numeric(18,2) NOT NULL CHECK (amount > 0),
  consumed   numeric(18,2) NOT NULL DEFAULT 0 CHECK (consumed >= 0),
  status     text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED')),
  created_by uuid NOT NULL REFERENCES iam.users(id),
  created_at timestamptz NOT NULL DEFAULT now()
);
-- +goose StatementEnd

-- +goose Down
DROP TABLE cost.hq_inventory_budgets, cost.eac_lines, cost.eac_reviews, cost.vo_lines, cost.variation_orders, cost.budget_transfers,
  cost.budget_ledger, cost.project_budgets, cost.boq_lines, cost.boqs,
  project.progress_entries, project.daily_reports, project.task_dependencies, project.baseline_tasks, project.schedule_tasks,
  project.schedule_baselines, project.guarantees, project.payment_milestones, project.client_contracts, project.project_members,
  project.projects, project.wbs_codes;
