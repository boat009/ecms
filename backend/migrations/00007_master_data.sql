-- +goose Up
-- +goose StatementBegin

-- ---------------------------------------------------------------- สินค้า (FR-3.0, TOA #26)
ALTER TABLE inventory.items ADD COLUMN version integer NOT NULL DEFAULT 1;
CREATE TABLE inventory.item_revisions (
  id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  item_id           uuid NOT NULL REFERENCES inventory.items(id),
  revision          integer NOT NULL,
  name              text NOT NULL,
  spec              text NOT NULL,
  unit              text NOT NULL,
  item_type         text NOT NULL CHECK (item_type IN ('CONSUMABLE','REUSABLE')),
  reference_price   numeric(18,6) CHECK (reference_price >= 0),
  qty_tolerance_pct numeric(5,2) NOT NULL CHECK (qty_tolerance_pct >= 0),
  is_active         boolean NOT NULL,
  reason            text NOT NULL,
  status            text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED')),
  created_by        uuid NOT NULL REFERENCES iam.users(id),
  created_at        timestamptz NOT NULL DEFAULT now(),
  UNIQUE (item_id, revision)
);
CREATE UNIQUE INDEX item_revisions_one_open ON inventory.item_revisions (item_id) WHERE status IN ('DRAFT','PENDING_APPROVAL','RETURNED');
COMMENT ON TABLE inventory.item_revisions IS 'ข้อมูลที่ขออนุมัติของรหัสสินค้า รหัสที่ใช้งานอยู่ใช้ค่าเดิมต่อไปจนกว่า TOA #26 จะอนุมัติ';

-- ---------------------------------------------------------------- คู่ค้า (FR-3.1, TOA #14)
ALTER TABLE procurement.vendors ADD COLUMN version integer NOT NULL DEFAULT 1;
ALTER TABLE procurement.vendors DROP CONSTRAINT vendors_status_check;
ALTER TABLE procurement.vendors ADD CONSTRAINT vendors_status_check
  CHECK (status IN ('REQUESTED','DRAFT','PENDING_APPROVAL','RETURNED','ACTIVE','ON_HOLD_BANK','REJECTED','INACTIVE'));
ALTER TABLE procurement.vendors DROP CONSTRAINT vendors_tax_id_branch_no_key;
CREATE UNIQUE INDEX vendors_no_duplicate ON procurement.vendors (tax_id, branch_no) WHERE status <> 'REJECTED';
ALTER TABLE procurement.vendors ADD CONSTRAINT vendors_branch_no_check CHECK (branch_no ~ '^[0-9]{5}$');

ALTER TABLE procurement.vendor_bank_accounts DROP CONSTRAINT vendor_bank_accounts_status_check;
ALTER TABLE procurement.vendor_bank_accounts ADD CONSTRAINT vendor_bank_accounts_status_check
  CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','ACTIVE','REJECTED','SUPERSEDED'));
CREATE UNIQUE INDEX vendor_bank_one_open ON procurement.vendor_bank_accounts (vendor_id) WHERE status IN ('DRAFT','PENDING_APPROVAL','RETURNED');

-- ---------------------------------------------------------------- BOQ (FR-0.1, TOA #13)
ALTER TABLE cost.boqs ADD COLUMN version integer NOT NULL DEFAULT 1;
ALTER TABLE cost.boq_lines ADD COLUMN line_no integer;
UPDATE cost.boq_lines l SET line_no = n.no FROM (SELECT id, row_number() OVER (PARTITION BY boq_id ORDER BY id) AS no FROM cost.boq_lines) n WHERE n.id = l.id;
ALTER TABLE cost.boq_lines ALTER COLUMN line_no SET NOT NULL;
ALTER TABLE cost.boq_lines ADD UNIQUE (boq_id, line_no);
DROP INDEX cost.boq_lines_boq;
CREATE UNIQUE INDEX boqs_one_open ON cost.boqs (project_id) WHERE status IN ('DRAFT','PENDING_APPROVAL','RETURNED','APPROVED_LOCKED');
COMMENT ON INDEX cost.boqs_one_open IS 'โครงการหนึ่งมี BOQ ที่ใช้งานได้ฉบับเดียว ฉบับใหม่สร้างได้เมื่อฉบับเดิมไม่ได้รับอนุมัติ';

-- TC-BOQ-001: แก้ตัวเลขตรงที่ฐานข้อมูลระหว่างรออนุมัติหรือหลังล็อกไม่ได้
CREATE FUNCTION cost.lock_boq_lines() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF (TG_OP <> 'INSERT' AND EXISTS (SELECT 1 FROM cost.boqs WHERE id = OLD.boq_id AND status IN ('PENDING_APPROVAL','APPROVED_LOCKED')))
     OR (TG_OP <> 'DELETE' AND EXISTS (SELECT 1 FROM cost.boqs WHERE id = NEW.boq_id AND status IN ('PENDING_APPROVAL','APPROVED_LOCKED'))) THEN
    RAISE EXCEPTION 'BOQ is locked' USING ERRCODE = 'check_violation', CONSTRAINT = 'boq_locked';
  END IF;
  RETURN coalesce(NEW, OLD);
END $$;
CREATE TRIGGER lock_boq_lines BEFORE INSERT OR UPDATE OR DELETE ON cost.boq_lines FOR EACH ROW EXECUTE FUNCTION cost.lock_boq_lines();
CREATE FUNCTION cost.lock_boq() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF OLD.status = 'APPROVED_LOCKED' THEN
    RAISE EXCEPTION 'BOQ is locked' USING ERRCODE = 'check_violation', CONSTRAINT = 'boq_locked';
  END IF;
  RETURN coalesce(NEW, OLD);
END $$;
CREATE TRIGGER lock_boq BEFORE UPDATE OR DELETE ON cost.boqs FOR EACH ROW EXECUTE FUNCTION cost.lock_boq();

-- ---------------------------------------------------------------- สัญญาลูกค้า (FR-1.0, TOA #22)
CREATE FUNCTION project.lock_milestones() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  IF EXISTS (SELECT 1 FROM project.client_contracts WHERE status = 'APPROVED_LOCKED'
             AND id IN (CASE WHEN TG_OP <> 'INSERT' THEN OLD.contract_id END, CASE WHEN TG_OP <> 'DELETE' THEN NEW.contract_id END)) THEN
    RAISE EXCEPTION 'contract is locked' USING ERRCODE = 'check_violation', CONSTRAINT = 'contract_locked';
  END IF;
  RETURN coalesce(NEW, OLD);
END $$;
CREATE TRIGGER lock_milestones BEFORE INSERT OR UPDATE OR DELETE ON project.payment_milestones FOR EACH ROW EXECUTE FUNCTION project.lock_milestones();

-- RBAC Matrix ไม่มีคอลัมน์สัญญาลูกค้าและ WBS จึงแยกสิทธิ์ตามผู้บันทึก ผู้อนุมัติ และผู้ใช้ข้อมูลต่อ
INSERT INTO iam.role_permissions (role_code, resource, action)
SELECT role_code, resource, unnest(actions) FROM (VALUES
  ('SENIOR_PM', 'contract', ARRAY['CREATE','READ','UPDATE','APPROVE']),
  ('ACCOUNTING_MANAGER', 'contract', ARRAY['READ','APPROVE']),
  ('MD', 'contract', ARRAY['READ']),
  ('CFO', 'contract', ARRAY['READ']),
  ('PM', 'contract', ARRAY['READ']),
  ('QS_MANAGER', 'contract', ARRAY['READ']),
  ('SENIOR_QS', 'contract', ARRAY['READ']),
  ('COST_CONTROL_MANAGER', 'contract', ARRAY['READ']),
  ('SENIOR_COST_ENGINEER', 'contract', ARRAY['READ']),
  ('SENIOR_ACCOUNTANT', 'contract', ARRAY['READ']),
  ('INTERNAL_AUDIT', 'contract', ARRAY['READ']),
  ('COST_CONTROL_MANAGER', 'wbs', ARRAY['CREATE','READ','UPDATE']),
  ('SENIOR_COST_ENGINEER', 'wbs', ARRAY['READ']),
  ('QS_MANAGER', 'wbs', ARRAY['READ']),
  ('SENIOR_QS', 'wbs', ARRAY['READ']),
  ('INTERNAL_AUDIT', 'wbs', ARRAY['READ'])
) AS p(role_code, resource, actions);

GRANT SELECT, INSERT, UPDATE, DELETE ON inventory.item_revisions TO ecms_app;
-- +goose StatementEnd

-- +goose Down
DELETE FROM iam.role_permissions WHERE resource IN ('contract','wbs');
DROP TRIGGER lock_milestones ON project.payment_milestones;
DROP FUNCTION project.lock_milestones;
DROP TRIGGER lock_boq ON cost.boqs;
DROP TRIGGER lock_boq_lines ON cost.boq_lines;
DROP FUNCTION cost.lock_boq, cost.lock_boq_lines;
DROP INDEX cost.boqs_one_open;
ALTER TABLE cost.boq_lines DROP COLUMN line_no;
CREATE INDEX boq_lines_boq ON cost.boq_lines (boq_id);
ALTER TABLE cost.boqs DROP COLUMN version;
DROP INDEX procurement.vendor_bank_one_open, procurement.vendors_no_duplicate;
ALTER TABLE procurement.vendor_bank_accounts DROP CONSTRAINT vendor_bank_accounts_status_check;
ALTER TABLE procurement.vendor_bank_accounts ADD CONSTRAINT vendor_bank_accounts_status_check CHECK (status IN ('PENDING_APPROVAL','ACTIVE','REJECTED','SUPERSEDED'));
ALTER TABLE procurement.vendors DROP CONSTRAINT vendors_branch_no_check, DROP CONSTRAINT vendors_status_check, DROP COLUMN version;
ALTER TABLE procurement.vendors ADD CONSTRAINT vendors_status_check CHECK (status IN ('REQUESTED','PENDING_APPROVAL','ACTIVE','ON_HOLD_BANK','REJECTED','INACTIVE')),
  ADD UNIQUE (tax_id, branch_no);
DROP TABLE inventory.item_revisions;
ALTER TABLE inventory.items DROP COLUMN version;
