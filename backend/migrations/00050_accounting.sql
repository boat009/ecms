-- +goose Up
-- +goose StatementBegin

-- ---------------------------------------------------------------- การอนุมัติ: ผู้ที่ห้ามอนุมัติเฉพาะเอกสาร (SOD-03)
ALTER TABLE core.approval_requests ADD COLUMN excluded_users uuid[] NOT NULL DEFAULT '{}';
COMMENT ON COLUMN core.approval_requests.excluded_users IS 'SOD-03: ผู้แก้หรืออนุมัติบัญชีธนาคารของคู่ค้า ห้ามอนุมัติจ่ายเงินให้คู่ค้ารายนั้น ใช้กับผู้แทนและการส่งต่อเมื่อเกิน SLA ด้วย';

-- ---------------------------------------------------------------- เจ้าหนี้ (FR-5.1, TOA #20)
ALTER TABLE finance.ap_invoices
  ADD COLUMN project_id uuid REFERENCES project.projects(id),
  ADD COLUMN received_amount numeric(18,2),
  ADD COLUMN unlock_reason text,
  ADD COLUMN cancel_reason text,
  ADD COLUMN version integer NOT NULL DEFAULT 1,
  DROP CONSTRAINT ap_invoices_match_status_check,
  ADD CONSTRAINT ap_invoices_match_status_check CHECK (match_status IN ('PENDING','MATCHED','ON_HOLD_MATCH','UNLOCKED','CANCELLED')),
  DROP CONSTRAINT ap_invoices_vendor_id_invoice_no_key;
UPDATE finance.ap_invoices i SET project_id = coalesce(
  (SELECT project_id FROM procurement.purchase_orders WHERE id = i.po_id), (SELECT project_id FROM subcon.ipcs WHERE id = i.ipc_id),
  (SELECT project_id FROM subcon.retention_releases WHERE id = i.retention_release_id));
CREATE UNIQUE INDEX ap_invoices_no_duplicate ON finance.ap_invoices (vendor_id, invoice_no) WHERE match_status <> 'CANCELLED';
CREATE INDEX ap_invoices_po ON finance.ap_invoices (po_id);
COMMENT ON COLUMN finance.ap_invoices.received_amount IS 'มูลค่าที่รับจริงตามราคาใน PO ใช้เทียบ 3-Way Match';
COMMENT ON COLUMN finance.ap_invoices.project_id IS 'ว่างคือใบแจ้งหนี้ของ PO เข้าคลัง HQ เห็นเฉพาะผู้ที่ดูได้ทุกโครงการ';

CREATE TABLE finance.ap_invoice_lines (
  invoice_id uuid NOT NULL REFERENCES finance.ap_invoices(id),
  po_line_id uuid NOT NULL REFERENCES procurement.po_lines(id),
  received_qty numeric(18,4) NOT NULL,
  qty        numeric(18,4) NOT NULL CHECK (qty > 0),
  amount     numeric(18,2) NOT NULL CHECK (amount >= 0),
  PRIMARY KEY (invoice_id, po_line_id)
);
CREATE UNIQUE INDEX invoice_receipts_once ON finance.invoice_receipts (gr_id);
COMMENT ON INDEX finance.invoice_receipts_once IS 'ใบรับของหนึ่งใบตั้งหนี้ได้ครั้งเดียว ใบแจ้งหนี้ที่ยกเลิกจะคืนใบรับของให้ใช้ใหม่';

-- ---------------------------------------------------------------- จ่ายเงิน (TOA #11)
ALTER TABLE finance.ap_payments
  ADD COLUMN pay_on date NOT NULL DEFAULT current_date,
  ADD COLUMN note text NOT NULL DEFAULT '',
  ADD COLUMN version integer NOT NULL DEFAULT 1,
  DROP CONSTRAINT ap_payments_status_check,
  ADD CONSTRAINT ap_payments_status_check CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED','EXPORTED_LOCKED','PAID','CANCELLED'));
ALTER TABLE finance.ap_payments ALTER COLUMN pay_on DROP DEFAULT;
CREATE INDEX ap_payment_lines_invoice ON finance.ap_payment_lines (invoice_id);

-- ---------------------------------------------------------------- วางบิลลูกค้า (FR-5.4, TOA #18)
ALTER TABLE finance.ar_billings
  ADD COLUMN kind text NOT NULL DEFAULT 'PROGRESS' CHECK (kind IN ('ADVANCE','PROGRESS','RETENTION')),
  ADD COLUMN description text NOT NULL DEFAULT '',
  ADD COLUMN vat_rate numeric(5,2) NOT NULL DEFAULT 7 CHECK (vat_rate BETWEEN 0 AND 100),
  ADD COLUMN client_reference text NOT NULL DEFAULT '',
  ADD COLUMN version integer NOT NULL DEFAULT 1,
  DROP CONSTRAINT ar_billings_status_check,
  ADD CONSTRAINT ar_billings_status_check CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED','ETAX_ISSUED','ETAX_FAILED','PARTIALLY_PAID','PAID','CANCELLED')),
  ADD CONSTRAINT ar_billings_deductions CHECK (advance_deduct >= 0 AND retention_deduct >= 0 AND vat_amount >= 0 AND (kind = 'PROGRESS' OR advance_deduct = 0 AND retention_deduct = 0));
CREATE INDEX ar_billings_contract ON finance.ar_billings (contract_id);
COMMENT ON COLUMN finance.ar_billings.client_reference IS 'เลขที่ใบรับรองงวดงานที่ลูกค้าลงนาม ต้องมีก่อนส่งอนุมัติงวดงาน';
ALTER TABLE finance.ar_receipts
  ADD COLUMN project_id uuid NOT NULL REFERENCES project.projects(id),
  ADD COLUMN reference text NOT NULL DEFAULT '',
  ADD COLUMN created_at timestamptz NOT NULL DEFAULT now(),
  ADD COLUMN voided_by uuid REFERENCES iam.users(id),
  ADD COLUMN voided_at timestamptz,
  ADD COLUMN void_reason text,
  ADD CONSTRAINT ar_receipts_void CHECK (num_nulls(voided_by, voided_at, void_reason) IN (0, 3)),
  ADD CONSTRAINT ar_receipts_wht CHECK (wht_amount >= 0);
CREATE INDEX ar_receipts_billing ON finance.ar_receipts (billing_id);

ALTER TABLE project.guarantees ADD COLUMN reminded_days integer;
COMMENT ON COLUMN project.guarantees.reminded_days IS 'เกณฑ์วันก่อนหมดอายุล่าสุดที่แจ้งเตือนแล้ว ล้างเมื่อต่ออายุ';

-- ---------------------------------------------------------------- เงินสดย่อย (FR-5.7, TOA #23)
ALTER TABLE finance.petty_cash_funds ADD COLUMN version integer NOT NULL DEFAULT 1;
ALTER TABLE finance.petty_cash_vouchers
  ADD COLUMN note text NOT NULL DEFAULT '',
  ADD COLUMN version integer NOT NULL DEFAULT 1,
  DROP CONSTRAINT petty_cash_vouchers_status_check,
  ADD CONSTRAINT petty_cash_vouchers_status_check CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED','CANCELLED'));
CREATE UNIQUE INDEX petty_cash_one_replenishment ON finance.petty_cash_vouchers (fund_id) WHERE kind = 'REPLENISHMENT' AND status IN ('DRAFT','PENDING_APPROVAL','RETURNED');
ALTER TABLE finance.cash_counts
  ADD COLUMN project_id uuid NOT NULL REFERENCES project.projects(id),
  ADD COLUMN created_at timestamptz NOT NULL DEFAULT now();
COMMENT ON COLUMN finance.cash_counts.system_balance IS 'เงินสดที่ควรมี: ยอดกองทุนหักใบจ่ายที่ส่งแล้วแต่ยังไม่อนุมัติ';

-- ---------------------------------------------------------------- โอนงบและ EAC (TOA #8, #16)
ALTER TABLE cost.budget_transfers
  ADD COLUMN version integer NOT NULL DEFAULT 1,
  DROP CONSTRAINT budget_transfers_status_check,
  ADD CONSTRAINT budget_transfers_status_check CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED','CANCELLED'));
ALTER TABLE cost.eac_reviews
  ADD COLUMN doc_no text NOT NULL UNIQUE,
  ADD COLUMN note text NOT NULL DEFAULT '',
  ADD COLUMN version integer NOT NULL DEFAULT 1;
COMMENT ON COLUMN cost.eac_lines.actual_to_date IS 'ต้นทุนที่เข้า POC ถึงสิ้นงวด ไม่รวม Uninstalled และรายการ exclude_from_poc';

-- ---------------------------------------------------------------- รับรู้รายได้และสำรองขาดทุน (FR-5.2, 5.3)
ALTER TABLE finance.revenue_recognitions ADD COLUMN eac_version integer NOT NULL;
ALTER TABLE finance.onerous_provisions
  ADD COLUMN project_id uuid NOT NULL REFERENCES project.projects(id),
  ADD COLUMN doc_no text NOT NULL UNIQUE,
  ADD COLUMN created_at timestamptz NOT NULL DEFAULT now(),
  DROP CONSTRAINT onerous_provisions_recognition_id_key,
  DROP CONSTRAINT onerous_provisions_status_check,
  ADD CONSTRAINT onerous_provisions_status_check CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED','SUPERSEDED'));
CREATE UNIQUE INDEX onerous_provisions_one_open ON finance.onerous_provisions (project_id) WHERE status = 'PENDING_APPROVAL';

-- ---------------------------------------------------------------- ปิดงวด (FR-5.5, TOA #25)
ALTER TABLE finance.period_reopens DROP CONSTRAINT period_reopens_status_check,
  ADD CONSTRAINT period_reopens_status_check CHECK (status IN ('PENDING_APPROVAL','APPROVED','REJECTED','RETURNED'));
CREATE UNIQUE INDEX period_reopens_one_open ON finance.period_reopens (period) WHERE status = 'PENDING_APPROVAL';

-- ---------------------------------------------------------------- ยอดยกมา (FR-5.6)
ALTER TABLE finance.opening_balances
  ADD COLUMN doc_no text NOT NULL UNIQUE,
  ADD COLUMN cumulative_billing numeric(18,2) NOT NULL DEFAULT 0 CHECK (cumulative_billing >= 0),
  ADD COLUMN retention_held numeric(18,2) NOT NULL DEFAULT 0 CHECK (retention_held >= 0),
  ADD COLUMN advance_balance numeric(18,2) NOT NULL DEFAULT 0 CHECK (advance_balance >= 0),
  ADD COLUMN previous_poc_pct numeric(9,6) NOT NULL DEFAULT 0 CHECK (previous_poc_pct BETWEEN 0 AND 100),
  ADD COLUMN version integer NOT NULL DEFAULT 1,
  DROP CONSTRAINT opening_balances_status_check,
  ADD CONSTRAINT opening_balances_status_check CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','LOCKED','CANCELLED'));
CREATE UNIQUE INDEX opening_balances_project ON finance.opening_balances (project_id) WHERE status NOT IN ('REJECTED','CANCELLED');
CREATE UNIQUE INDEX opening_balances_warehouse ON finance.opening_balances (warehouse_id) WHERE status NOT IN ('REJECTED','CANCELLED');
COMMENT ON COLUMN finance.opening_balances.advance_balance IS 'เงินล่วงหน้าที่รับจากลูกค้าแล้วแต่ยังหักคืนไม่หมด';

INSERT INTO core.system_control_parameters (key, value, description) VALUES
  ('ecl_loss_rates', '{"CURRENT":0,"D1_30":1,"D31_60":5,"D61_90":20,"OVER_90":50}', 'FR-5.4: อัตราผลขาดทุนด้านเครดิต (ร้อยละ) ตามอายุลูกหนี้ ค่าตั้งต้นรอฝ่ายบัญชียืนยัน');

-- ---------------------------------------------------------------- สิทธิ์ (SRS 4.1 ไม่มีคอลัมน์งวดบัญชีและยอดยกมา)
INSERT INTO iam.role_permissions (role_code, resource, action)
SELECT role_code, resource, unnest(actions) FROM (VALUES
  ('PM', 'ar_billing', ARRAY['READ']), -- ผู้อนุมัติขั้นแรกตาม TOA #18 ต้องเปิดดูบิลของโครงการตนเองได้
  ('MD', 'closing', ARRAY['READ']),
  ('CFO', 'closing', ARRAY['READ','APPROVE']),
  ('COST_CONTROL_MANAGER', 'closing', ARRAY['READ','APPROVE']),
  ('SENIOR_COST_ENGINEER', 'closing', ARRAY['READ']),
  ('ACCOUNTING_MANAGER', 'closing', ARRAY['READ','UPDATE','APPROVE']),
  ('SENIOR_ACCOUNTANT', 'closing', ARRAY['CREATE','READ']),
  ('INTERNAL_AUDIT', 'closing', ARRAY['READ']),
  ('CFO', 'opening_balance', ARRAY['READ']),
  ('COST_CONTROL_MANAGER', 'opening_balance', ARRAY['READ','APPROVE']),
  ('WAREHOUSE_MANAGER', 'opening_balance', ARRAY['READ','APPROVE']),
  ('ACCOUNTING_MANAGER', 'opening_balance', ARRAY['READ','APPROVE']),
  ('SENIOR_ACCOUNTANT', 'opening_balance', ARRAY['CREATE','READ','UPDATE']),
  ('INTERNAL_AUDIT', 'opening_balance', ARRAY['READ'])
) AS p(role_code, resource, actions);

-- ---------------------------------------------------------------- Row-Level Security ของตารางที่เพิ่ม project_id
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['finance.ap_invoices','finance.ar_receipts','finance.cash_counts','finance.onerous_provisions'] LOOP
    EXECUTE format('ALTER TABLE %s ENABLE ROW LEVEL SECURITY', t);
    EXECUTE format('CREATE POLICY project_scope ON %s USING (iam.can_see_project(project_id))', t);
  END LOOP;
END $$;
GRANT SELECT, INSERT, UPDATE, DELETE ON finance.ap_invoice_lines TO ecms_app;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DO $$
DECLARE t text;
BEGIN
  FOREACH t IN ARRAY ARRAY['finance.ap_invoices','finance.ar_receipts','finance.cash_counts','finance.onerous_provisions'] LOOP
    EXECUTE format('DROP POLICY project_scope ON %s', t);
    EXECUTE format('ALTER TABLE %s DISABLE ROW LEVEL SECURITY', t);
  END LOOP;
END $$;
DELETE FROM iam.role_permissions WHERE resource IN ('closing','opening_balance') OR (role_code, resource, action) = ('PM', 'ar_billing', 'READ');
DELETE FROM core.system_control_parameters WHERE key = 'ecl_loss_rates';
DROP INDEX finance.opening_balances_project, finance.opening_balances_warehouse;
ALTER TABLE finance.opening_balances DROP COLUMN doc_no, DROP COLUMN cumulative_billing, DROP COLUMN retention_held, DROP COLUMN advance_balance, DROP COLUMN previous_poc_pct, DROP COLUMN version,
  DROP CONSTRAINT opening_balances_status_check, ADD CONSTRAINT opening_balances_status_check CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','LOCKED'));
DROP INDEX finance.period_reopens_one_open;
ALTER TABLE finance.period_reopens DROP CONSTRAINT period_reopens_status_check, ADD CONSTRAINT period_reopens_status_check CHECK (status IN ('PENDING_APPROVAL','APPROVED','REJECTED'));
DROP INDEX finance.onerous_provisions_one_open;
ALTER TABLE finance.onerous_provisions DROP COLUMN project_id, DROP COLUMN doc_no, DROP COLUMN created_at, ADD UNIQUE (recognition_id),
  DROP CONSTRAINT onerous_provisions_status_check, ADD CONSTRAINT onerous_provisions_status_check CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED'));
ALTER TABLE finance.revenue_recognitions DROP COLUMN eac_version;
COMMENT ON COLUMN cost.eac_lines.actual_to_date IS NULL;
ALTER TABLE cost.eac_reviews DROP COLUMN doc_no, DROP COLUMN note, DROP COLUMN version;
ALTER TABLE cost.budget_transfers DROP COLUMN version, DROP CONSTRAINT budget_transfers_status_check,
  ADD CONSTRAINT budget_transfers_status_check CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED'));
COMMENT ON COLUMN finance.cash_counts.system_balance IS NULL;
ALTER TABLE finance.cash_counts DROP COLUMN project_id, DROP COLUMN created_at;
DROP INDEX finance.petty_cash_one_replenishment;
ALTER TABLE finance.petty_cash_vouchers DROP COLUMN note, DROP COLUMN version, DROP CONSTRAINT petty_cash_vouchers_status_check,
  ADD CONSTRAINT petty_cash_vouchers_status_check CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED'));
ALTER TABLE finance.petty_cash_funds DROP COLUMN version;
ALTER TABLE project.guarantees DROP COLUMN reminded_days;
DROP INDEX finance.ar_receipts_billing;
ALTER TABLE finance.ar_receipts DROP CONSTRAINT ar_receipts_wht, DROP COLUMN project_id, DROP COLUMN reference, DROP COLUMN created_at, DROP COLUMN voided_by, DROP COLUMN voided_at, DROP COLUMN void_reason;
DROP INDEX finance.ar_billings_contract;
ALTER TABLE finance.ar_billings DROP CONSTRAINT ar_billings_deductions, DROP COLUMN kind, DROP COLUMN description, DROP COLUMN vat_rate, DROP COLUMN client_reference, DROP COLUMN version, DROP CONSTRAINT ar_billings_status_check,
  ADD CONSTRAINT ar_billings_status_check CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED','ETAX_ISSUED','ETAX_FAILED','PARTIALLY_PAID','PAID'));
DROP INDEX finance.ap_payment_lines_invoice;
ALTER TABLE finance.ap_payments DROP COLUMN pay_on, DROP COLUMN note, DROP COLUMN version, DROP CONSTRAINT ap_payments_status_check,
  ADD CONSTRAINT ap_payments_status_check CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED','EXPORTED_LOCKED','PAID'));
DROP INDEX finance.invoice_receipts_once, finance.ap_invoices_po, finance.ap_invoices_no_duplicate;
DROP TABLE finance.ap_invoice_lines;
ALTER TABLE finance.ap_invoices DROP COLUMN project_id, DROP COLUMN received_amount, DROP COLUMN unlock_reason, DROP COLUMN cancel_reason, DROP COLUMN version,
  DROP CONSTRAINT ap_invoices_match_status_check, ADD CONSTRAINT ap_invoices_match_status_check CHECK (match_status IN ('PENDING','MATCHED','ON_HOLD_MATCH','UNLOCKED')),
  ADD UNIQUE (vendor_id, invoice_no);
ALTER TABLE core.approval_requests DROP COLUMN excluded_users;
-- +goose StatementEnd
