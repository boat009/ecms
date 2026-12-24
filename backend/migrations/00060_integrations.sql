-- +goose Up
-- +goose StatementBegin

-- ---------------------------------------------------------------- ไฟล์ธนาคารและสถานะจ่ายแล้ว (FR-7.2)
ALTER TABLE finance.bank_exports
  ADD COLUMN doc_no text NOT NULL UNIQUE,
  ADD COLUMN key_id text NOT NULL;
COMMENT ON COLUMN finance.bank_exports.key_id IS 'กุญแจที่ใช้เข้ารหัสไฟล์ใน object storage เพราะในไฟล์มีเลขบัญชีเต็ม';
COMMENT ON COLUMN finance.bank_exports.sha256 IS 'SHA-256 ของไฟล์ที่ผู้ใช้ดาวน์โหลด ใช้เทียบก่อนอัปโหลดเข้าธนาคาร';
ALTER TABLE finance.ap_payments
  ADD COLUMN posting_date date,
  ADD COLUMN paid_by uuid REFERENCES iam.users(id),
  ADD COLUMN bank_reference text NOT NULL DEFAULT '',
  ADD CONSTRAINT ap_payments_paid CHECK (num_nonnulls(paid_on, posting_date, paid_by) = CASE status WHEN 'PAID' THEN 3 ELSE 0 END);
CREATE INDEX ap_payments_export ON finance.ap_payments (bank_export_id);

-- ---------------------------------------------------------------- ใบสำคัญบัญชีและ ERP (FR-7.1)
ALTER TABLE finance.coa_mappings ALTER COLUMN account_code DROP NOT NULL, ADD CONSTRAINT coa_mappings_code CHECK (account_code <> '');
COMMENT ON TABLE finance.coa_mappings IS 'รหัสบัญชีของแต่ละเหตุการณ์ ว่างคือฝ่ายบัญชียังไม่กำหนด JV ที่ใช้เหตุการณ์นั้นจะยังไม่ถูกส่งเข้า ERP';
INSERT INTO finance.coa_mappings (event, leg, description)
SELECT event, leg, CASE leg WHEN 'DEBIT' THEN debit ELSE credit END FROM (VALUES
  ('STOCK_RECEIPT_HQ', 'วัสดุคงคลัง HQ', 'รับของรอใบแจ้งหนี้'),
  ('STOCK_RECEIPT_SITE', 'วัสดุหน้างาน (Uninstalled)', 'รับของรอใบแจ้งหนี้'),
  ('SHIP_HQ', 'ของระหว่างทาง', 'วัสดุคงคลัง HQ'),
  ('SHIP_SITE', 'ของระหว่างทาง', 'วัสดุหน้างาน (Uninstalled)'),
  ('SHIP_FREIGHT', 'ของระหว่างทาง', 'ค่าขนส่งค้างจ่าย'),
  ('SHIP_EQUIPMENT', 'ของระหว่างทาง', 'อุปกรณ์หมุนเวียนที่ไซต์'),
  ('RECEIVE_HQ', 'วัสดุคงคลัง HQ', 'ของระหว่างทาง'),
  ('RECEIVE_SITE', 'วัสดุหน้างาน (Uninstalled)', 'ของระหว่างทาง'),
  ('RECEIVE_EQUIPMENT', 'อุปกรณ์หมุนเวียนที่ไซต์', 'ของระหว่างทาง'),
  ('MATERIAL_ISSUE', 'ต้นทุนงานก่อสร้าง: วัสดุ', 'วัสดุหน้างาน (Uninstalled)'),
  ('WRITE_OFF_HQ', 'ขาดทุนจากของสูญหาย', 'วัสดุคงคลัง HQ'),
  ('WRITE_OFF_SITE', 'ขาดทุนจากของสูญหาย', 'วัสดุหน้างาน (Uninstalled)'),
  ('WRITE_OFF_IN_TRANSIT', 'ขาดทุนจากของสูญหาย', 'ของระหว่างทาง'),
  ('WRITE_DOWN', 'ขาดทุนจากมูลค่าสินค้าลดลง', 'ค่าเผื่อมูลค่าสินค้าลดลง'),
  ('EQUIPMENT_LOST', 'ขาดทุนจากของสูญหาย', 'อุปกรณ์หมุนเวียนที่ไซต์'),
  ('EQUIPMENT_DAMAGED', 'ค่าซ่อมอุปกรณ์หมุนเวียน', 'ค่าซ่อมค้างจ่าย'),
  ('EQUIPMENT_RENT', 'ต้นทุนงานก่อสร้าง: ค่าเช่าอุปกรณ์', 'รายได้ค่าเช่าภายใน'),
  ('LABOR', 'ต้นทุนงานก่อสร้าง: ค่าแรงและเครื่องจักร', 'ค่าแรงค้างจ่าย'),
  ('REWORK', 'ต้นทุนงานแก้ที่เบิกลูกค้าไม่ได้', 'ต้นทุนค้างจ่าย'),
  ('SUBCON_COST', 'ต้นทุนงานก่อสร้าง: ผู้รับเหมาช่วง', 'เจ้าหนี้การค้า'),
  ('SUBCON_ADVANCE', 'เจ้าหนี้การค้า', 'เงินจ่ายล่วงหน้าผู้รับเหมาช่วง'),
  ('SUBCON_RETENTION', 'เจ้าหนี้การค้า', 'เงินประกันผลงานค้างจ่าย'),
  ('RETENTION_RELEASE', 'เงินประกันผลงานค้างจ่าย', 'เจ้าหนี้การค้า'),
  ('INVOICE_PO', 'รับของรอใบแจ้งหนี้', 'เจ้าหนี้การค้า'),
  ('INVOICE_VARIANCE', 'ผลต่างราคาซื้อ', 'รับของรอใบแจ้งหนี้'),
  ('INPUT_VAT', 'ภาษีซื้อ', 'เจ้าหนี้การค้า'),
  ('WHT_PAYABLE', 'เจ้าหนี้การค้า', 'ภาษีหัก ณ ที่จ่ายค้างนำส่ง'),
  ('PAYMENT', 'เจ้าหนี้การค้า', 'เงินฝากธนาคาร'),
  ('PETTY_CASH_FUND', 'เงินสดย่อย', 'เงินฝากธนาคาร'),
  ('PETTY_CASH_EXPENSE', 'ต้นทุนงานก่อสร้าง: เงินสดย่อย', 'เงินสดย่อย'),
  ('PETTY_CASH_REFILL', 'เงินสดย่อย', 'เงินฝากธนาคาร'),
  ('BILL_PROGRESS', 'ลูกหนี้การค้า', 'สินทรัพย์/หนี้สินที่เกิดจากสัญญา'),
  ('BILL_ADVANCE', 'ลูกหนี้การค้า', 'เงินรับล่วงหน้าจากลูกค้า'),
  ('BILL_RETENTION', 'ลูกหนี้การค้า', 'ลูกหนี้เงินประกันผลงาน'),
  ('BILL_ADVANCE_DEDUCT', 'เงินรับล่วงหน้าจากลูกค้า', 'ลูกหนี้การค้า'),
  ('BILL_RETENTION_DEDUCT', 'ลูกหนี้เงินประกันผลงาน', 'ลูกหนี้การค้า'),
  ('OUTPUT_VAT', 'ลูกหนี้การค้า', 'ภาษีขาย'),
  ('RECEIPT', 'เงินฝากธนาคาร', 'ลูกหนี้การค้า'),
  ('RECEIPT_WHT', 'ภาษีถูกหัก ณ ที่จ่าย', 'ลูกหนี้การค้า'),
  ('REVENUE', 'สินทรัพย์/หนี้สินที่เกิดจากสัญญา', 'รายได้ค่าก่อสร้าง'),
  ('ONEROUS', 'ขาดทุนจากสัญญาที่สร้างภาระ', 'ประมาณการหนี้สินสัญญาขาดทุน'),
  ('ECL', 'ผลขาดทุนด้านเครดิต', 'ค่าเผื่อผลขาดทุนด้านเครดิต')
) AS e(event, debit, credit) CROSS JOIN (VALUES ('DEBIT'), ('CREDIT')) AS l(leg);

ALTER TABLE integration.gl_batches
  ADD COLUMN doc_no text NOT NULL UNIQUE,
  ADD COLUMN tries integer NOT NULL DEFAULT 0,
  ADD COLUMN error text,
  ADD COLUMN posted_at timestamptz,
  ADD COLUMN confirmed_by uuid REFERENCES iam.users(id);
COMMENT ON COLUMN integration.gl_batches.confirmed_by IS 'ผู้ยืนยันว่านำเข้า ERP ด้วยไฟล์เอง ว่างคือส่งผ่าน API';
ALTER TABLE finance.journal_vouchers ADD COLUMN doc_no text NOT NULL UNIQUE;
CREATE INDEX journal_vouchers_source ON finance.journal_vouchers (source_type, source_id);
CREATE INDEX journal_vouchers_posting ON finance.journal_vouchers (posting_date);
CREATE INDEX journal_vouchers_batch ON finance.journal_vouchers (batch_id);
COMMENT ON COLUMN finance.journal_vouchers.jv_unique_id IS 'Idempotency Key ที่ ERP ใช้กันรายการซ้ำ: ชนิดเอกสาร:id:ลำดับการแก้';
ALTER TABLE finance.jv_lines
  ALTER COLUMN account_code DROP NOT NULL,
  ADD COLUMN event text NOT NULL,
  ADD COLUMN leg text NOT NULL,
  ADD FOREIGN KEY (event, leg) REFERENCES finance.coa_mappings(event, leg);
CREATE INDEX jv_lines_jv ON finance.jv_lines (jv_id);
COMMENT ON COLUMN finance.jv_lines.account_code IS 'รหัสบัญชีตาม coa_mappings ณ ตอนจัดชุดส่ง ว่างคือยังไม่ได้จัดชุด';

-- ---------------------------------------------------------------- HR (FR-7.3) และ e-Tax (FR-7.4)
ALTER TABLE integration.hr_events ADD COLUMN key_id text NOT NULL;
CREATE INDEX hr_events_received ON integration.hr_events (received_at DESC);
ALTER TABLE integration.etax_submissions
  ADD COLUMN tries integer NOT NULL DEFAULT 0,
  ADD COLUMN error_message text,
  ADD COLUMN reference text,
  ADD COLUMN finished_at timestamptz;
CREATE UNIQUE INDEX etax_submissions_one_open ON integration.etax_submissions (billing_id) WHERE status = 'SENT';
ALTER TABLE core.attachments DROP CONSTRAINT attachments_source_check,
  ADD CONSTRAINT attachments_source_check CHECK (source IN ('IN_APP_CAMERA','ATTACHED_FROM_FILE','EXTERNAL_SYSTEM'));

-- ---------------------------------------------------------------- สิทธิ์ (SRS 4.1 ไม่มีคอลัมน์ของหน้าเหล่านี้)
INSERT INTO iam.role_permissions (role_code, resource, action)
SELECT role_code, resource, unnest(actions) FROM (VALUES
  ('CFO', 'gl', ARRAY['READ']),
  ('ACCOUNTING_MANAGER', 'gl', ARRAY['CREATE','READ','UPDATE']),
  ('SENIOR_ACCOUNTANT', 'gl', ARRAY['CREATE','READ']),
  ('INTERNAL_AUDIT', 'gl', ARRAY['READ']),
  ('SYSTEM_ADMIN', 'integration', ARRAY['READ']),
  ('INTERNAL_AUDIT', 'integration', ARRAY['READ']),
  ('MD', 'report', ARRAY['READ']),
  ('CFO', 'report', ARRAY['READ']),
  ('SENIOR_PM', 'report', ARRAY['READ']),
  ('PM', 'report', ARRAY['READ']),
  ('COST_CONTROL_MANAGER', 'report', ARRAY['READ']),
  ('SENIOR_COST_ENGINEER', 'report', ARRAY['READ']),
  ('ACCOUNTING_MANAGER', 'report', ARRAY['READ']),
  ('SENIOR_ACCOUNTANT', 'report', ARRAY['READ']),
  ('WAREHOUSE_MANAGER', 'report', ARRAY['READ']),
  ('INTERNAL_AUDIT', 'report', ARRAY['READ']),
  ('INTERNAL_AUDIT', 'control_exception', ARRAY['READ','UPDATE']),
  ('CFO', 'control_exception', ARRAY['READ','UPDATE']),
  ('COST_CONTROL_MANAGER', 'control_exception', ARRAY['READ','UPDATE']),
  ('INTERNAL_AUDIT', 'access_review', ARRAY['READ','UPDATE']),
  ('SYSTEM_ADMIN', 'access_review', ARRAY['READ'])
) AS p(role_code, resource, actions);
CREATE INDEX control_exceptions_open ON core.control_exceptions (raised_at) WHERE reviewed_at IS NULL;
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX core.control_exceptions_open;
DELETE FROM iam.role_permissions WHERE resource IN ('gl','integration','report','control_exception','access_review');
ALTER TABLE core.attachments DROP CONSTRAINT attachments_source_check,
  ADD CONSTRAINT attachments_source_check CHECK (source IN ('IN_APP_CAMERA','ATTACHED_FROM_FILE'));
DROP INDEX integration.etax_submissions_one_open, integration.hr_events_received;
ALTER TABLE integration.etax_submissions DROP COLUMN tries, DROP COLUMN error_message, DROP COLUMN reference, DROP COLUMN finished_at;
ALTER TABLE integration.hr_events DROP COLUMN key_id;
COMMENT ON COLUMN finance.jv_lines.account_code IS NULL;
DROP INDEX finance.jv_lines_jv;
ALTER TABLE finance.jv_lines DROP COLUMN event, DROP COLUMN leg, ALTER COLUMN account_code SET NOT NULL;
COMMENT ON COLUMN finance.journal_vouchers.jv_unique_id IS NULL;
DROP INDEX finance.journal_vouchers_source, finance.journal_vouchers_posting, finance.journal_vouchers_batch;
ALTER TABLE finance.journal_vouchers DROP COLUMN doc_no;
ALTER TABLE integration.gl_batches DROP COLUMN doc_no, DROP COLUMN tries, DROP COLUMN error, DROP COLUMN posted_at, DROP COLUMN confirmed_by;
DELETE FROM finance.coa_mappings;
COMMENT ON TABLE finance.coa_mappings IS NULL;
ALTER TABLE finance.coa_mappings DROP CONSTRAINT coa_mappings_code, ALTER COLUMN account_code SET NOT NULL;
DROP INDEX finance.ap_payments_export;
ALTER TABLE finance.ap_payments DROP CONSTRAINT ap_payments_paid, DROP COLUMN posting_date, DROP COLUMN paid_by, DROP COLUMN bank_reference;
COMMENT ON COLUMN finance.bank_exports.sha256 IS NULL;
ALTER TABLE finance.bank_exports DROP COLUMN doc_no, DROP COLUMN key_id;
-- +goose StatementEnd
