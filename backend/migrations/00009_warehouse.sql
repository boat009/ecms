-- +goose Up
-- +goose StatementBegin

-- ---------------------------------------------------------------- คลัง
CREATE UNIQUE INDEX warehouses_one_site ON inventory.warehouses (project_id) WHERE kind = 'SITE';
CREATE UNIQUE INDEX warehouses_one_central ON inventory.warehouses (kind) WHERE kind <> 'SITE';
INSERT INTO inventory.warehouses (code, name, kind) VALUES
  ('HQ', 'คลังสำนักงานใหญ่', 'HQ'),
  ('TRANSIT', 'ของระหว่างทาง', 'IN_TRANSIT');

-- ทุกโครงการมีคลังหน้างานหนึ่งคลังเสมอ
CREATE FUNCTION inventory.create_site_warehouse() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
  INSERT INTO inventory.warehouses (code, name, kind, project_id) VALUES ('SITE-' || NEW.code, 'คลังหน้างาน ' || NEW.code, 'SITE', NEW.id);
  RETURN NEW;
END $$;
INSERT INTO inventory.warehouses (code, name, kind, project_id) SELECT 'SITE-' || code, 'คลังหน้างาน ' || code, 'SITE', id FROM project.projects;
CREATE TRIGGER site_warehouse AFTER INSERT ON project.projects FOR EACH ROW EXECUTE FUNCTION inventory.create_site_warehouse();

-- ---------------------------------------------------------------- สต็อกต่อ WBS
-- ของในคลังหน้างานผูกกับ WBS ที่ซื้อหรือเบิกมา มูลค่าสต็อกจึงเท่ากับถัง Uninstalled ของ WBS นั้นเสมอ คลัง HQ และของระหว่างทางไม่มี WBS
ALTER TABLE inventory.stock_reservations DROP CONSTRAINT stock_reservations_warehouse_id_item_id_fkey;
ALTER TABLE inventory.stock_balances DROP CONSTRAINT stock_balances_pkey;
ALTER TABLE inventory.stock_balances ADD COLUMN wbs_id uuid REFERENCES project.wbs_codes(id);
ALTER TABLE inventory.stock_balances ADD CONSTRAINT stock_balances_key UNIQUE NULLS NOT DISTINCT (warehouse_id, item_id, wbs_id);
ALTER TABLE inventory.stock_balances ADD CONSTRAINT stock_balances_reorder CHECK (reorder_qty > 0 AND reorder_point >= 0 OR reorder_qty IS NULL AND reorder_point IS NULL);
ALTER TABLE inventory.stock_movements ADD COLUMN wbs_id uuid REFERENCES project.wbs_codes(id);

-- จองได้ทั้งจากใบเบิก (MR) และใบโอนที่ออกจากคลังหน้างาน
ALTER TABLE inventory.stock_reservations
  ALTER COLUMN mr_line_id DROP NOT NULL,
  ADD COLUMN sto_line_id uuid UNIQUE REFERENCES inventory.sto_lines(id),
  ADD COLUMN wbs_id uuid REFERENCES project.wbs_codes(id),
  ADD FOREIGN KEY (warehouse_id) REFERENCES inventory.warehouses(id),
  ADD FOREIGN KEY (item_id) REFERENCES inventory.items(id),
  ADD CHECK (num_nonnulls(mr_line_id, sto_line_id) = 1);

-- ---------------------------------------------------------------- ใบเบิกและใบโอน (FR-3.7)
ALTER TABLE inventory.material_requisitions ADD COLUMN purpose text NOT NULL DEFAULT '', ADD COLUMN needed_by date;
ALTER TABLE inventory.stock_transfer_orders
  ADD COLUMN reason text NOT NULL DEFAULT '',
  DROP CONSTRAINT stock_transfer_orders_status_check,
  ADD CONSTRAINT stock_transfer_orders_status_check
    CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED','IN_TRANSIT','RECEIVED','DISCREPANCY_ON_HOLD','AUTO_RELEASED','CANCELLED'));
ALTER TABLE inventory.sto_lines ADD COLUMN received_value numeric(18,2);
CREATE UNIQUE INDEX stock_transfer_orders_one_per_mr ON inventory.stock_transfer_orders (mr_id);

-- ---------------------------------------------------------------- ตรวจนับและปรับยอด (FR-3.5)
ALTER TABLE inventory.stock_counts
  ADD COLUMN created_by uuid NOT NULL REFERENCES iam.users(id),
  ADD COLUMN submitted_at timestamptz,
  ADD COLUMN reconciled_at timestamptz,
  ADD COLUMN version integer NOT NULL DEFAULT 1,
  DROP CONSTRAINT stock_counts_status_check,
  ADD CONSTRAINT stock_counts_status_check CHECK (status IN ('COUNTING','SUBMITTED','RECONCILED','CANCELLED'));
CREATE UNIQUE INDEX stock_counts_one_open ON inventory.stock_counts (warehouse_id) WHERE status = 'COUNTING';
ALTER TABLE inventory.stock_adjustments
  ADD COLUMN wbs_id uuid REFERENCES project.wbs_codes(id),
  ADD COLUMN version integer NOT NULL DEFAULT 1;

-- SRS 4.1 หมายเหตุ 4 ให้ CFO อนุมัติค่าเผื่อ แต่ไม่ได้ระบุผู้จัดทำ: บัญชีอาวุโสเป็นผู้เสนอ
INSERT INTO iam.role_permissions (role_code, resource, action) VALUES
  ('SENIOR_ACCOUNTANT', 'stock_valuation', 'CREATE'),
  ('QC_ENGINEER', 'stock', 'READ'),
  ('QC_ENGINEER', 'gr', 'READ');
-- +goose StatementEnd

-- +goose Down
-- ใช้เฉพาะเครื่องพัฒนา เพราะลบเอกสารและความเคลื่อนไหวของคลังทั้งหมด
ALTER TABLE inventory.stock_movements DISABLE TRIGGER append_only;
TRUNCATE inventory.warehouses CASCADE;
ALTER TABLE inventory.stock_movements ENABLE TRIGGER append_only;
DELETE FROM iam.role_permissions WHERE resource = 'stock_valuation' OR (role_code, resource, action) IN (('QC_ENGINEER', 'stock', 'READ'), ('QC_ENGINEER', 'gr', 'READ'));
ALTER TABLE inventory.stock_adjustments DROP COLUMN wbs_id, DROP COLUMN version;
DROP INDEX inventory.stock_counts_one_open;
ALTER TABLE inventory.stock_counts DROP CONSTRAINT stock_counts_status_check, DROP COLUMN created_by, DROP COLUMN submitted_at, DROP COLUMN reconciled_at, DROP COLUMN version,
  ADD CONSTRAINT stock_counts_status_check CHECK (status IN ('COUNTING','SUBMITTED','RECONCILED'));
DROP INDEX inventory.stock_transfer_orders_one_per_mr;
ALTER TABLE inventory.sto_lines DROP COLUMN received_value;
ALTER TABLE inventory.stock_transfer_orders DROP COLUMN reason, DROP CONSTRAINT stock_transfer_orders_status_check,
  ADD CONSTRAINT stock_transfer_orders_status_check CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED','IN_TRANSIT','RECEIVED','DISCREPANCY_ON_HOLD','CANCELLED'));
ALTER TABLE inventory.material_requisitions DROP COLUMN purpose, DROP COLUMN needed_by;
DROP TABLE inventory.stock_reservations;
ALTER TABLE inventory.stock_movements DROP COLUMN wbs_id;
ALTER TABLE inventory.stock_balances DROP CONSTRAINT stock_balances_reorder, DROP CONSTRAINT stock_balances_key, DROP COLUMN wbs_id, ADD PRIMARY KEY (warehouse_id, item_id);
CREATE TABLE inventory.stock_reservations (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  mr_line_id   uuid NOT NULL UNIQUE REFERENCES inventory.mr_lines(id),
  warehouse_id uuid NOT NULL,
  item_id      uuid NOT NULL,
  qty          numeric(18,4) NOT NULL CHECK (qty > 0),
  unit_cost    numeric(18,6) NOT NULL,
  committed_amount numeric(18,2) NOT NULL,
  expires_at   timestamptz NOT NULL,
  status       text NOT NULL DEFAULT 'ACTIVE' CHECK (status IN ('ACTIVE','SHIPPED','RELEASED')),
  CONSTRAINT stock_reservations_warehouse_id_item_id_fkey FOREIGN KEY (warehouse_id, item_id) REFERENCES inventory.stock_balances(warehouse_id, item_id)
);
CREATE INDEX stock_reservations_expiry ON inventory.stock_reservations (expires_at) WHERE status = 'ACTIVE';
GRANT SELECT, INSERT, UPDATE, DELETE ON inventory.stock_reservations TO ecms_app;
DROP TRIGGER site_warehouse ON project.projects;
DROP FUNCTION inventory.create_site_warehouse;
DROP INDEX inventory.warehouses_one_site, inventory.warehouses_one_central;
