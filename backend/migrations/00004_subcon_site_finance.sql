-- +goose Up
-- +goose StatementBegin
CREATE TABLE subcon.contracts (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  doc_no        text NOT NULL UNIQUE,
  project_id    uuid NOT NULL REFERENCES project.projects(id),
  vendor_id     uuid NOT NULL REFERENCES procurement.vendors(id),
  scope         text NOT NULL,
  total_amount  numeric(18,2) NOT NULL CHECK (total_amount > 0),
  advance_pct   numeric(5,2) NOT NULL DEFAULT 0 CHECK (advance_pct BETWEEN 0 AND 100),
  retention_pct numeric(5,2) NOT NULL DEFAULT 0 CHECK (retention_pct BETWEEN 0 AND 100),
  vat_pct       numeric(5,2) NOT NULL DEFAULT 7,
  wht_pct       numeric(5,2) NOT NULL DEFAULT 3,
  warranty_until date,
  over_budget   boolean NOT NULL DEFAULT false,
  status        text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED','PARTIALLY_CERTIFIED','CLOSED','SHORT_CLOSED','VOIDED','CANCELLED')),
  created_by    uuid NOT NULL REFERENCES iam.users(id),
  created_at    timestamptz NOT NULL DEFAULT now(),
  version       integer NOT NULL DEFAULT 1
);

CREATE TABLE subcon.contract_lines (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  contract_id uuid NOT NULL REFERENCES subcon.contracts(id),
  wbs_id      uuid NOT NULL REFERENCES project.wbs_codes(id),
  description text NOT NULL,
  amount      numeric(18,2) NOT NULL CHECK (amount > 0)
);

CREATE TABLE site.inspection_requests (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  doc_no       text NOT NULL UNIQUE,
  project_id   uuid NOT NULL REFERENCES project.projects(id),
  purpose      text NOT NULL CHECK (purpose IN ('SUBCON_WORK','CONSUMABLE_RETURN','EQUIPMENT_RETURN','MATERIAL_SPEC')),
  wbs_id       uuid REFERENCES project.wbs_codes(id),
  contract_id  uuid REFERENCES subcon.contracts(id),
  result       text CHECK (result IN ('PASSED','FAILED')),
  status       text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','QC_PASSED','NCR_OPEN','NCR_CLOSED')),
  inspected_by uuid REFERENCES iam.users(id),
  inspected_at timestamptz,
  created_by   uuid NOT NULL REFERENCES iam.users(id),
  created_at   timestamptz NOT NULL DEFAULT now(),
  CHECK (status <> 'QC_PASSED' OR result = 'PASSED')
);
ALTER TABLE inventory.stock_transfer_orders ADD FOREIGN KEY (condition_inspection_id) REFERENCES site.inspection_requests(id);

CREATE TABLE site.ncrs (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  inspection_id uuid NOT NULL REFERENCES site.inspection_requests(id),
  description   text NOT NULL,
  corrective_action text,
  closed_by     uuid REFERENCES iam.users(id),
  closed_at     timestamptz
);

CREATE TABLE site.safety_reports (
  id          uuid PRIMARY KEY,
  project_id  uuid NOT NULL REFERENCES project.projects(id),
  report_date date NOT NULL,
  risk_level  text NOT NULL CHECK (risk_level IN ('LOW','MEDIUM','HIGH')),
  finding     text NOT NULL,
  action_taken text,
  created_by  uuid NOT NULL REFERENCES iam.users(id),
  created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE site.workers (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  employee_id    text NOT NULL UNIQUE,
  display_name   text NOT NULL,
  kind           text NOT NULL CHECK (kind IN ('LABOR','MACHINE')),
  status         text NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE','TERMINATED')),
  synced_at      timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE site.wage_rates (
  worker_id       uuid NOT NULL REFERENCES site.workers(id),
  effective_from  date NOT NULL,
  hourly_rate_enc bytea NOT NULL,
  key_id          text NOT NULL,
  PRIMARY KEY (worker_id, effective_from)
);
COMMENT ON TABLE site.wage_rates IS 'FR-7.3: เข้ารหัสระดับแอป ไม่มี API ใดส่งค่านี้ออกไปหน้าจอ';

CREATE TABLE site.timesheets (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id  uuid NOT NULL REFERENCES project.projects(id),
  work_date   date NOT NULL,
  status      text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_L1_APPROVAL','RETURNED','APPROVED')),
  created_by  uuid NOT NULL REFERENCES iam.users(id),
  created_at  timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE site.timesheet_lines (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  timesheet_id uuid NOT NULL REFERENCES site.timesheets(id),
  worker_id    uuid NOT NULL REFERENCES site.workers(id),
  wbs_id       uuid NOT NULL REFERENCES project.wbs_codes(id),
  hours        numeric(5,2) NOT NULL CHECK (hours > 0 AND hours <= 24),
  cost_amount  numeric(18,2),
  UNIQUE (timesheet_id, worker_id, wbs_id)
);

-- ---------------------------------------------------------------- subcon IPC
CREATE TABLE subcon.ipcs (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  doc_no          text NOT NULL UNIQUE,
  contract_id     uuid NOT NULL REFERENCES subcon.contracts(id),
  project_id      uuid NOT NULL REFERENCES project.projects(id),
  period_no       integer NOT NULL,
  inspection_id   uuid REFERENCES site.inspection_requests(id),
  gross_amount    numeric(18,2) NOT NULL CHECK (gross_amount > 0),
  advance_deduct  numeric(18,2) NOT NULL DEFAULT 0,
  retention_deduct numeric(18,2) NOT NULL DEFAULT 0,
  vat_amount      numeric(18,2) NOT NULL DEFAULT 0,
  wht_amount      numeric(18,2) NOT NULL DEFAULT 0,
  net_payable     numeric(18,2) NOT NULL,
  document_date   date NOT NULL,
  posting_date    date,
  status          text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','CERTIFIED','POSTED_TO_AP')),
  created_by      uuid NOT NULL REFERENCES iam.users(id),
  created_at      timestamptz NOT NULL DEFAULT now(),
  UNIQUE (contract_id, period_no),
  CHECK (net_payable = gross_amount - advance_deduct - retention_deduct + vat_amount - wht_amount),
  CHECK (status IN ('DRAFT','RETURNED') OR inspection_id IS NOT NULL)
);

CREATE TABLE subcon.ipc_lines (
  ipc_id           uuid NOT NULL REFERENCES subcon.ipcs(id),
  contract_line_id uuid NOT NULL REFERENCES subcon.contract_lines(id),
  amount           numeric(18,2) NOT NULL CHECK (amount > 0),
  PRIMARY KEY (ipc_id, contract_line_id)
);

CREATE TABLE subcon.retention_releases (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  doc_no      text NOT NULL UNIQUE,
  contract_id uuid NOT NULL REFERENCES subcon.contracts(id),
  amount      numeric(18,2) NOT NULL CHECK (amount > 0),
  status      text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED')),
  created_by  uuid NOT NULL REFERENCES iam.users(id),
  created_at  timestamptz NOT NULL DEFAULT now()
);

-- ---------------------------------------------------------------- finance
CREATE TABLE finance.accounting_periods (
  period     date PRIMARY KEY CHECK (extract(day FROM period) = 1),
  status     text NOT NULL DEFAULT 'OPEN' CHECK (status IN ('OPEN','CLOSED','REOPENED')),
  closed_by  uuid REFERENCES iam.users(id),
  closed_at  timestamptz
);

CREATE TABLE finance.period_reopens (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  period     date NOT NULL REFERENCES finance.accounting_periods(period),
  reason     text NOT NULL,
  status     text NOT NULL DEFAULT 'PENDING_APPROVAL' CHECK (status IN ('PENDING_APPROVAL','APPROVED','REJECTED')),
  created_by uuid NOT NULL REFERENCES iam.users(id),
  created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE finance.ap_invoices (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  vendor_id     uuid NOT NULL REFERENCES procurement.vendors(id),
  invoice_no    text NOT NULL,
  po_id         uuid REFERENCES procurement.purchase_orders(id),
  ipc_id        uuid UNIQUE REFERENCES subcon.ipcs(id),
  net_amount    numeric(18,2) NOT NULL CHECK (net_amount > 0),
  vat_amount    numeric(18,2) NOT NULL DEFAULT 0,
  wht_amount    numeric(18,2) NOT NULL DEFAULT 0,
  document_date date NOT NULL,
  posting_date  date NOT NULL,
  due_date      date NOT NULL,
  match_status  text NOT NULL DEFAULT 'PENDING' CHECK (match_status IN ('PENDING','MATCHED','ON_HOLD_MATCH','UNLOCKED')),
  hold_reason   text,
  created_by    uuid NOT NULL REFERENCES iam.users(id),
  created_at    timestamptz NOT NULL DEFAULT now(),
  UNIQUE (vendor_id, invoice_no),
  CHECK ((po_id IS NULL) <> (ipc_id IS NULL))
);

CREATE TABLE finance.invoice_receipts (
  invoice_id uuid NOT NULL REFERENCES finance.ap_invoices(id),
  gr_id      uuid NOT NULL REFERENCES procurement.goods_receipts(id),
  PRIMARY KEY (invoice_id, gr_id)
);

CREATE TABLE finance.bank_exports (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  file_name   text NOT NULL,
  object_key  text NOT NULL,
  sha256      bytea NOT NULL,
  total_amount numeric(18,2) NOT NULL,
  exported_by uuid NOT NULL REFERENCES iam.users(id),
  exported_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE finance.ap_payments (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  doc_no         text NOT NULL UNIQUE,
  vendor_id      uuid NOT NULL REFERENCES procurement.vendors(id),
  bank_account_id uuid NOT NULL REFERENCES procurement.vendor_bank_accounts(id),
  amount         numeric(18,2) NOT NULL CHECK (amount > 0),
  status         text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED','EXPORTED_LOCKED','PAID')),
  bank_export_id uuid REFERENCES finance.bank_exports(id),
  paid_on        date,
  created_by     uuid NOT NULL REFERENCES iam.users(id),
  created_at     timestamptz NOT NULL DEFAULT now(),
  CHECK ((status IN ('EXPORTED_LOCKED','PAID')) = (bank_export_id IS NOT NULL))
);

CREATE TABLE finance.ap_payment_lines (
  payment_id uuid NOT NULL REFERENCES finance.ap_payments(id),
  invoice_id uuid NOT NULL REFERENCES finance.ap_invoices(id),
  amount     numeric(18,2) NOT NULL CHECK (amount > 0),
  PRIMARY KEY (payment_id, invoice_id)
);

CREATE TABLE finance.ar_billings (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  doc_no        text NOT NULL UNIQUE,
  project_id    uuid NOT NULL REFERENCES project.projects(id),
  contract_id   uuid NOT NULL REFERENCES project.client_contracts(id),
  milestone_id  uuid REFERENCES project.payment_milestones(id),
  gross_amount  numeric(18,2) NOT NULL CHECK (gross_amount > 0),
  advance_deduct numeric(18,2) NOT NULL DEFAULT 0,
  retention_deduct numeric(18,2) NOT NULL DEFAULT 0,
  vat_amount    numeric(18,2) NOT NULL DEFAULT 0,
  document_date date NOT NULL,
  posting_date  date,
  due_date      date NOT NULL,
  status        text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED','ETAX_ISSUED','ETAX_FAILED','PARTIALLY_PAID','PAID')),
  created_by    uuid NOT NULL REFERENCES iam.users(id),
  created_at    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE finance.ar_receipts (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  billing_id  uuid NOT NULL REFERENCES finance.ar_billings(id),
  received_on date NOT NULL,
  amount      numeric(18,2) NOT NULL CHECK (amount > 0),
  wht_amount  numeric(18,2) NOT NULL DEFAULT 0,
  posting_date date NOT NULL,
  created_by  uuid NOT NULL REFERENCES iam.users(id)
);

CREATE TABLE finance.ecl_provisions (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  period      date NOT NULL REFERENCES finance.accounting_periods(period),
  project_id  uuid NOT NULL REFERENCES project.projects(id),
  aging_bucket text NOT NULL CHECK (aging_bucket IN ('CURRENT','D1_30','D31_60','D61_90','OVER_90')),
  exposure    numeric(18,2) NOT NULL,
  loss_rate   numeric(7,4) NOT NULL CHECK (loss_rate BETWEEN 0 AND 100),
  provision   numeric(18,2) NOT NULL,
  UNIQUE (period, project_id, aging_bucket)
);

CREATE TABLE finance.petty_cash_funds (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id   uuid NOT NULL UNIQUE REFERENCES project.projects(id),
  custodian_id uuid NOT NULL REFERENCES iam.users(id),
  imprest_limit numeric(18,2) NOT NULL CHECK (imprest_limit > 0),
  balance      numeric(18,2) NOT NULL CHECK (balance >= 0),
  CHECK (balance <= imprest_limit)
);

CREATE TABLE finance.petty_cash_vouchers (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  doc_no        text NOT NULL UNIQUE,
  fund_id       uuid NOT NULL REFERENCES finance.petty_cash_funds(id),
  project_id    uuid NOT NULL REFERENCES project.projects(id),
  kind          text NOT NULL CHECK (kind IN ('EXPENSE','REPLENISHMENT')),
  wbs_id        uuid REFERENCES project.wbs_codes(id),
  payee         text NOT NULL,
  category      text NOT NULL,
  amount        numeric(18,2) NOT NULL CHECK (amount > 0),
  split_flagged boolean NOT NULL DEFAULT false,
  document_date date NOT NULL,
  posting_date  date,
  status        text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED')),
  created_by    uuid NOT NULL REFERENCES iam.users(id),
  created_at    timestamptz NOT NULL DEFAULT now(),
  submitted_at  timestamptz,
  CHECK (kind <> 'EXPENSE' OR wbs_id IS NOT NULL)
);
CREATE INDEX petty_cash_split_check ON finance.petty_cash_vouchers (project_id, payee, submitted_at);

CREATE TABLE finance.cash_counts (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  fund_id      uuid NOT NULL REFERENCES finance.petty_cash_funds(id),
  counted_on   date NOT NULL,
  counted_by   uuid NOT NULL REFERENCES iam.users(id),
  system_balance numeric(18,2) NOT NULL,
  counted_amount numeric(18,2) NOT NULL CHECK (counted_amount >= 0),
  note         text
);

CREATE TABLE finance.revenue_recognitions (
  id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  project_id        uuid NOT NULL REFERENCES project.projects(id),
  period            date NOT NULL REFERENCES finance.accounting_periods(period),
  eac_id            uuid NOT NULL REFERENCES cost.eac_reviews(id),
  contract_value    numeric(18,2) NOT NULL,
  poc_cost          numeric(18,2) NOT NULL,
  eac_amount        numeric(18,2) NOT NULL CHECK (eac_amount > 0),
  poc_pct           numeric(9,6) NOT NULL CHECK (poc_pct BETWEEN 0 AND 100),
  cumulative_revenue numeric(18,2) NOT NULL,
  cumulative_billing numeric(18,2) NOT NULL,
  contract_balance  numeric(18,2) NOT NULL,
  created_by        uuid NOT NULL REFERENCES iam.users(id),
  created_at        timestamptz NOT NULL DEFAULT now(),
  UNIQUE (project_id, period),
  CHECK (contract_balance = cumulative_revenue - cumulative_billing)
);
COMMENT ON COLUMN finance.revenue_recognitions.contract_balance IS 'บวก = Contract Asset, ลบ = Contract Liability';

CREATE TABLE finance.onerous_provisions (
  id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  recognition_id   uuid NOT NULL UNIQUE REFERENCES finance.revenue_recognitions(id),
  expected_loss    numeric(18,2) NOT NULL CHECK (expected_loss >= 0),
  recognized_loss  numeric(18,2) NOT NULL CHECK (recognized_loss >= 0),
  required_balance numeric(18,2) NOT NULL CHECK (required_balance >= 0),
  adjustment       numeric(18,2) NOT NULL,
  status           text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED')),
  created_by       uuid NOT NULL REFERENCES iam.users(id)
);

CREATE TABLE finance.opening_balances (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  scope        text NOT NULL CHECK (scope IN ('PROJECT','STOCK')),
  project_id   uuid REFERENCES project.projects(id),
  warehouse_id uuid REFERENCES inventory.warehouses(id),
  as_of        date NOT NULL,
  trial_balance_total numeric(18,2) NOT NULL,
  imported_total numeric(18,2) NOT NULL,
  lines        jsonb NOT NULL,
  status       text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','LOCKED')),
  created_by   uuid NOT NULL REFERENCES iam.users(id),
  created_at   timestamptz NOT NULL DEFAULT now(),
  CHECK ((scope = 'PROJECT') = (project_id IS NOT NULL)),
  CHECK ((scope = 'STOCK') = (warehouse_id IS NOT NULL)),
  CHECK (status NOT IN ('PENDING_APPROVAL','LOCKED') OR trial_balance_total = imported_total)
);

CREATE TABLE finance.coa_mappings (
  event       text NOT NULL,
  leg         text NOT NULL CHECK (leg IN ('DEBIT','CREDIT')),
  account_code text NOT NULL,
  description text NOT NULL,
  PRIMARY KEY (event, leg)
);

-- ---------------------------------------------------------------- integration
CREATE TABLE integration.gl_batches (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  batch_date   date NOT NULL,
  triggered_by uuid NOT NULL REFERENCES iam.users(id),
  total_debit  numeric(18,2) NOT NULL,
  total_credit numeric(18,2) NOT NULL,
  erp_debit    numeric(18,2),
  erp_credit   numeric(18,2),
  status       text NOT NULL DEFAULT 'READY' CHECK (status IN ('READY','POSTED','FAILED')),
  created_at   timestamptz NOT NULL DEFAULT now(),
  CHECK (total_debit = total_credit)
);

CREATE TABLE finance.journal_vouchers (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  jv_unique_id  text NOT NULL UNIQUE,
  source_type   text NOT NULL,
  source_id     uuid NOT NULL,
  project_id    uuid REFERENCES project.projects(id),
  document_date date NOT NULL,
  posting_date  date NOT NULL,
  batch_id      uuid REFERENCES integration.gl_batches(id),
  erp_reference text,
  status        text NOT NULL DEFAULT 'READY' CHECK (status IN ('READY','POSTED','FAILED')),
  created_at    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE finance.jv_lines (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  jv_id        uuid NOT NULL REFERENCES finance.journal_vouchers(id),
  account_code text NOT NULL,
  wbs_id       uuid REFERENCES project.wbs_codes(id),
  debit        numeric(18,2) NOT NULL DEFAULT 0 CHECK (debit >= 0),
  credit       numeric(18,2) NOT NULL DEFAULT 0 CHECK (credit >= 0),
  CHECK ((debit = 0) <> (credit = 0))
);

CREATE TABLE integration.hr_events (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  external_id text NOT NULL UNIQUE,
  channel     text NOT NULL CHECK (channel IN ('WEBHOOK','DAILY_BATCH')),
  employee_id text,
  payload_enc bytea NOT NULL,
  status      text NOT NULL DEFAULT 'RECEIVED' CHECK (status IN ('RECEIVED','APPLIED','REJECTED')),
  error       text,
  received_at timestamptz NOT NULL DEFAULT now(),
  applied_at  timestamptz
);

CREATE TABLE integration.etax_submissions (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  billing_id   uuid NOT NULL REFERENCES finance.ar_billings(id),
  attempt      integer NOT NULL,
  status       text NOT NULL CHECK (status IN ('SENT','ISSUED','FAILED')),
  error_code   text,
  signed_pdf   uuid REFERENCES core.attachments(id),
  signed_xml   uuid REFERENCES core.attachments(id),
  submitted_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (billing_id, attempt)
);
-- +goose StatementEnd

-- +goose Down
DROP TABLE integration.etax_submissions, integration.hr_events, finance.jv_lines, finance.journal_vouchers, integration.gl_batches,
  finance.coa_mappings, finance.opening_balances, finance.onerous_provisions, finance.revenue_recognitions, finance.cash_counts,
  finance.petty_cash_vouchers, finance.petty_cash_funds, finance.ecl_provisions, finance.ar_receipts, finance.ar_billings,
  finance.ap_payment_lines, finance.ap_payments, finance.bank_exports, finance.invoice_receipts, finance.ap_invoices,
  finance.period_reopens, finance.accounting_periods, subcon.retention_releases, subcon.ipc_lines, subcon.ipcs,
  site.timesheet_lines, site.timesheets, site.wage_rates, site.workers, site.safety_reports, site.ncrs;
ALTER TABLE inventory.stock_transfer_orders DROP CONSTRAINT stock_transfer_orders_condition_inspection_id_fkey;
DROP TABLE site.inspection_requests, subcon.contract_lines, subcon.contracts;
