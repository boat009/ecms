-- +goose Up
-- +goose StatementBegin

-- ---------------------------------------------------------------- งบคลังกลางและใบขอซื้อเติมคลัง (FR-3.2, TOA #1H และ #30)
ALTER TABLE cost.hq_inventory_budgets ADD COLUMN version integer NOT NULL DEFAULT 1;
ALTER TABLE procurement.purchase_requisitions ADD COLUMN budget_consumed numeric(18,2) NOT NULL DEFAULT 0 CHECK (budget_consumed >= 0);
COMMENT ON COLUMN procurement.purchase_requisitions.budget_consumed IS 'ยอดที่ใบขอซื้อเติมคลังใบนี้ตัดจากงบคลังกลางอยู่ ใช้ราคาประมาณการก่อนออก PO และราคาจริงหลัง PO อนุมัติ';

-- SRS 4.1 ไม่มีคอลัมน์งบคลังกลาง: ผู้จัดการคลังเสนอ แล้ว CFO และ MD อนุมัติตาม TOA #30
INSERT INTO iam.role_permissions (role_code, resource, action)
SELECT role_code, 'hq_budget', unnest(actions) FROM (VALUES
  ('WAREHOUSE_MANAGER', ARRAY['CREATE','READ','UPDATE']),
  ('CFO', ARRAY['READ','APPROVE']),
  ('MD', ARRAY['READ','APPROVE']),
  ('PROCUREMENT_MANAGER', ARRAY['READ']),
  ('COST_CONTROL_MANAGER', ARRAY['READ']),
  ('ACCOUNTING_MANAGER', ARRAY['READ']),
  ('SENIOR_ACCOUNTANT', ARRAY['READ']),
  ('INTERNAL_AUDIT', ARRAY['READ'])
) AS p(role_code, actions);

-- ---------------------------------------------------------------- ใบสั่งซื้อ (FR-3.3, TOA #3 และ #4)
ALTER TABLE procurement.purchase_orders
  ADD COLUMN submitted_at timestamptz,
  ADD COLUMN committed_amount numeric(18,2) NOT NULL DEFAULT 0 CHECK (committed_amount >= 0),
  ADD COLUMN split_flagged boolean NOT NULL DEFAULT false,
  ADD COLUMN close_reason text;
COMMENT ON COLUMN procurement.purchase_orders.committed_amount IS 'ยอด Committed ของ PO นี้ที่ยังค้างอยู่ในงบโครงการ ลดลงเมื่อรับของ ปิดยอด หรือยกเลิก';
CREATE INDEX purchase_orders_pr ON procurement.purchase_orders (pr_id);
CREATE INDEX purchase_orders_split_check ON procurement.purchase_orders (vendor_id, submitted_at);
ALTER TABLE procurement.po_lines ALTER COLUMN pr_line_id SET NOT NULL;
ALTER TABLE procurement.po_lines ADD UNIQUE (po_id, pr_line_id);

-- คู่เทียบผูกกับ PO เพราะใบขอซื้อหนึ่งใบแยกสั่งได้หลาย PO
ALTER TABLE procurement.quotations DROP COLUMN pr_id, DROP COLUMN is_selected;
ALTER TABLE procurement.quotations ADD COLUMN po_id uuid NOT NULL REFERENCES procurement.purchase_orders(id);
ALTER TABLE procurement.quotations ADD UNIQUE (po_id, vendor_id);

-- ---------------------------------------------------------------- ตรวจรับของ (FR-3.4)
ALTER TABLE procurement.goods_receipts ADD COLUMN note text NOT NULL DEFAULT '';
CREATE INDEX goods_receipts_po ON procurement.goods_receipts (po_id);
ALTER TABLE procurement.gr_lines ADD COLUMN value numeric(18,2) NOT NULL DEFAULT 0;
COMMENT ON COLUMN procurement.gr_lines.unit_cost IS 'ราคาใน PO เมื่อรับ และต้นทุนเฉลี่ยของคลังเมื่อคืนผู้ขาย';
-- +goose StatementEnd

-- +goose Down
ALTER TABLE procurement.gr_lines DROP COLUMN value;
DROP INDEX procurement.goods_receipts_po;
ALTER TABLE procurement.goods_receipts DROP COLUMN note;
ALTER TABLE procurement.quotations DROP COLUMN po_id, ADD COLUMN pr_id uuid NOT NULL REFERENCES procurement.purchase_requisitions(id),
  ADD COLUMN is_selected boolean NOT NULL DEFAULT false, ADD UNIQUE (pr_id, vendor_id);
ALTER TABLE procurement.po_lines DROP CONSTRAINT po_lines_po_id_pr_line_id_key;
ALTER TABLE procurement.po_lines ALTER COLUMN pr_line_id DROP NOT NULL;
DROP INDEX procurement.purchase_orders_pr, procurement.purchase_orders_split_check;
ALTER TABLE procurement.purchase_orders DROP COLUMN submitted_at, DROP COLUMN committed_amount, DROP COLUMN split_flagged, DROP COLUMN close_reason;
DELETE FROM iam.role_permissions WHERE resource = 'hq_budget';
ALTER TABLE procurement.purchase_requisitions DROP COLUMN budget_consumed;
ALTER TABLE cost.hq_inventory_budgets DROP COLUMN version;
