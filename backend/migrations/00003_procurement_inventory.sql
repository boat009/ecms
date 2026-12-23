-- +goose Up
-- +goose StatementBegin
CREATE TABLE inventory.items (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  code        text NOT NULL UNIQUE,
  name        text NOT NULL,
  spec        text NOT NULL DEFAULT '',
  unit        text NOT NULL,
  item_type   text NOT NULL CHECK (item_type IN ('CONSUMABLE','REUSABLE')),
  reference_price numeric(18,6) CHECK (reference_price >= 0),
  qty_tolerance_pct numeric(5,2) NOT NULL DEFAULT 0 CHECK (qty_tolerance_pct >= 0),
  status      text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','ACTIVE','INACTIVE')),
  created_by  uuid NOT NULL REFERENCES iam.users(id),
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX items_no_duplicate ON inventory.items (lower(regexp_replace(name || ' ' || spec, '\s+', '', 'g')), lower(unit))
  WHERE status IN ('PENDING_APPROVAL','ACTIVE');
COMMENT ON COLUMN inventory.items.reference_price IS 'ราคาอ้างอิงที่ระบบใช้คำนวณยอด PR เพราะผู้ขอหน้างานมองไม่เห็นราคา';
ALTER TABLE cost.boq_lines ADD FOREIGN KEY (item_id) REFERENCES inventory.items(id);

CREATE TABLE inventory.warehouses (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  code         text NOT NULL UNIQUE,
  name         text NOT NULL,
  kind         text NOT NULL CHECK (kind IN ('HQ','SITE','IN_TRANSIT')),
  project_id   uuid REFERENCES project.projects(id),
  custodian_id uuid REFERENCES iam.users(id),
  CHECK ((kind = 'SITE') = (project_id IS NOT NULL))
);

CREATE TABLE procurement.vendors (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  code       text NOT NULL UNIQUE,
  name       text NOT NULL,
  tax_id     text NOT NULL CHECK (tax_id ~ '^[0-9]{13}$'),
  branch_no  text NOT NULL DEFAULT '00000',
  vendor_type text NOT NULL CHECK (vendor_type IN ('SUPPLIER','SUBCONTRACTOR','BOTH')),
  credit_days integer NOT NULL DEFAULT 30 CHECK (credit_days >= 0),
  status     text NOT NULL DEFAULT 'REQUESTED' CHECK (status IN ('REQUESTED','PENDING_APPROVAL','ACTIVE','ON_HOLD_BANK','REJECTED','INACTIVE')),
  requested_by uuid REFERENCES iam.users(id),
  created_by uuid NOT NULL REFERENCES iam.users(id),
  created_at timestamptz NOT NULL DEFAULT now(),
  UNIQUE (tax_id, branch_no)
);

CREATE TABLE procurement.vendor_bank_accounts (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  vendor_id      uuid NOT NULL REFERENCES procurement.vendors(id),
  bank_code      text NOT NULL,
  account_name   text NOT NULL,
  account_no_enc bytea NOT NULL,
  account_no_last4 text NOT NULL,
  key_id         text NOT NULL,
  status         text NOT NULL DEFAULT 'PENDING_APPROVAL' CHECK (status IN ('PENDING_APPROVAL','ACTIVE','REJECTED','SUPERSEDED')),
  changed_by     uuid NOT NULL REFERENCES iam.users(id),
  changed_at     timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX vendor_bank_one_active ON procurement.vendor_bank_accounts (vendor_id) WHERE status = 'ACTIVE';

CREATE TABLE procurement.purchase_requisitions (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  doc_no         text NOT NULL UNIQUE,
  kind           text NOT NULL CHECK (kind IN ('SITE','HQ_REPLENISHMENT')),
  project_id     uuid REFERENCES project.projects(id),
  wbs_id         uuid REFERENCES project.wbs_codes(id),
  hq_budget_id   uuid REFERENCES cost.hq_inventory_budgets(id),
  needed_by      date NOT NULL,
  purpose        text NOT NULL,
  total_amount   numeric(18,2) NOT NULL CHECK (total_amount >= 0),
  over_budget    boolean NOT NULL DEFAULT false,
  split_flagged  boolean NOT NULL DEFAULT false,
  status         text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED','ORDERED','CANCELLED')),
  created_by     uuid NOT NULL REFERENCES iam.users(id),
  created_at     timestamptz NOT NULL DEFAULT now(),
  submitted_at   timestamptz,
  version        integer NOT NULL DEFAULT 1,
  CHECK (kind <> 'SITE' OR (project_id IS NOT NULL AND wbs_id IS NOT NULL)),
  CHECK (kind <> 'HQ_REPLENISHMENT' OR (project_id IS NULL AND hq_budget_id IS NOT NULL))
);
CREATE INDEX pr_split_check ON procurement.purchase_requisitions (project_id, wbs_id, submitted_at);

CREATE TABLE procurement.pr_lines (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  pr_id       uuid NOT NULL REFERENCES procurement.purchase_requisitions(id),
  line_no     integer NOT NULL,
  item_id     uuid NOT NULL REFERENCES inventory.items(id),
  qty         numeric(18,4) NOT NULL CHECK (qty > 0),
  est_unit_price numeric(18,6) NOT NULL CHECK (est_unit_price >= 0),
  amount      numeric(18,2) NOT NULL,
  UNIQUE (pr_id, line_no)
);

CREATE TABLE procurement.quotations (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  pr_id       uuid NOT NULL REFERENCES procurement.purchase_requisitions(id),
  vendor_id   uuid NOT NULL REFERENCES procurement.vendors(id),
  total_amount numeric(18,2) NOT NULL CHECK (total_amount > 0),
  valid_until date,
  is_selected boolean NOT NULL DEFAULT false,
  created_by  uuid NOT NULL REFERENCES iam.users(id),
  UNIQUE (pr_id, vendor_id)
);

CREATE TABLE procurement.purchase_orders (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  doc_no        text NOT NULL UNIQUE,
  revision      integer NOT NULL DEFAULT 0,
  pr_id         uuid NOT NULL REFERENCES procurement.purchase_requisitions(id),
  vendor_id     uuid NOT NULL REFERENCES procurement.vendors(id),
  deliver_to    uuid NOT NULL REFERENCES inventory.warehouses(id),
  project_id    uuid REFERENCES project.projects(id),
  is_single_source boolean NOT NULL DEFAULT false,
  single_source_reason text,
  payment_terms text NOT NULL,
  delivery_date date NOT NULL,
  total_amount  numeric(18,2) NOT NULL CHECK (total_amount > 0),
  vat_amount    numeric(18,2) NOT NULL DEFAULT 0,
  status        text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED','PARTIALLY_RECEIVED','CLOSED','SHORT_CLOSED','VOIDED','CANCELLED')),
  created_by    uuid NOT NULL REFERENCES iam.users(id),
  created_at    timestamptz NOT NULL DEFAULT now(),
  version       integer NOT NULL DEFAULT 1,
  CHECK (NOT is_single_source OR single_source_reason IS NOT NULL)
);

CREATE TABLE procurement.po_lines (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  po_id        uuid NOT NULL REFERENCES procurement.purchase_orders(id),
  line_no      integer NOT NULL,
  pr_line_id   uuid REFERENCES procurement.pr_lines(id),
  item_id      uuid NOT NULL REFERENCES inventory.items(id),
  wbs_id       uuid REFERENCES project.wbs_codes(id),
  qty          numeric(18,4) NOT NULL CHECK (qty > 0),
  received_qty numeric(18,4) NOT NULL DEFAULT 0 CHECK (received_qty >= 0),
  unit_price   numeric(18,6) NOT NULL CHECK (unit_price >= 0),
  amount       numeric(18,2) NOT NULL,
  UNIQUE (po_id, line_no)
);

CREATE TABLE procurement.po_revisions (
  po_id      uuid NOT NULL REFERENCES procurement.purchase_orders(id),
  revision   integer NOT NULL,
  snapshot   jsonb NOT NULL,
  reason     text NOT NULL,
  created_by uuid NOT NULL REFERENCES iam.users(id),
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (po_id, revision)
);

CREATE TABLE procurement.goods_receipts (
  id            uuid PRIMARY KEY,
  doc_no        text UNIQUE,
  kind          text NOT NULL CHECK (kind IN ('RECEIPT','VENDOR_RETURN')),
  po_id         uuid NOT NULL REFERENCES procurement.purchase_orders(id),
  warehouse_id  uuid NOT NULL REFERENCES inventory.warehouses(id),
  project_id    uuid REFERENCES project.projects(id),
  delivery_note_no text NOT NULL,
  document_date date NOT NULL,
  posting_date  date,
  received_by   uuid NOT NULL REFERENCES iam.users(id),
  substitute_reason text,
  status        text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','POSTED','EXCEPTION')),
  delayed_sync  boolean NOT NULL DEFAULT false,
  created_at    timestamptz NOT NULL DEFAULT now(),
  CHECK (status <> 'POSTED' OR posting_date IS NOT NULL)
);

CREATE TABLE procurement.gr_lines (
  id         uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  gr_id      uuid NOT NULL REFERENCES procurement.goods_receipts(id),
  po_line_id uuid NOT NULL REFERENCES procurement.po_lines(id),
  qty        numeric(18,4) NOT NULL CHECK (qty > 0),
  unit_cost  numeric(18,6) NOT NULL,
  UNIQUE (gr_id, po_line_id)
);

CREATE TABLE procurement.gr_exceptions (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  gr_id       uuid NOT NULL REFERENCES procurement.goods_receipts(id),
  po_line_id  uuid NOT NULL REFERENCES procurement.po_lines(id),
  excess_qty  numeric(18,4) NOT NULL CHECK (excess_qty > 0),
  resolution  text CHECK (resolution IN ('RETURN_TO_VENDOR','AMEND_PO')),
  resolved_by uuid REFERENCES iam.users(id),
  resolved_at timestamptz
);
COMMENT ON TABLE procurement.gr_exceptions IS 'NFR-1.2: ส่วนที่รับเกิน PO หลัง sync รอ PM ตรวจสอบ';

-- ---------------------------------------------------------------- inventory
CREATE TABLE inventory.stock_balances (
  warehouse_id uuid NOT NULL REFERENCES inventory.warehouses(id),
  item_id      uuid NOT NULL REFERENCES inventory.items(id),
  on_hand      numeric(18,4) NOT NULL DEFAULT 0 CHECK (on_hand >= 0),
  reserved     numeric(18,4) NOT NULL DEFAULT 0 CHECK (reserved >= 0),
  total_value  numeric(18,2) NOT NULL DEFAULT 0 CHECK (total_value >= 0),
  reorder_point numeric(18,4),
  reorder_qty  numeric(18,4),
  PRIMARY KEY (warehouse_id, item_id),
  CHECK (reserved <= on_hand),
  CHECK (on_hand > 0 OR total_value = 0)
);
COMMENT ON TABLE inventory.stock_balances IS 'Available = on_hand - reserved, ต้นทุนเฉลี่ย = total_value / on_hand';

CREATE TABLE inventory.stock_movements (
  id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  warehouse_id  uuid NOT NULL REFERENCES inventory.warehouses(id),
  item_id       uuid NOT NULL REFERENCES inventory.items(id),
  movement_type text NOT NULL CHECK (movement_type IN ('PO_RECEIPT','VENDOR_RETURN','SHIP_OUT','TRANSIT_IN','TRANSIT_OUT','TRANSFER_RECEIPT','ISSUE','SITE_RETURN','WRITE_OFF','COUNT_GAIN','OPENING')),
  qty           numeric(18,4) NOT NULL CHECK (qty <> 0),
  value         numeric(18,2) NOT NULL,
  source_type   text NOT NULL,
  source_id     uuid NOT NULL,
  document_date date NOT NULL,
  posting_date  date NOT NULL,
  created_by    uuid NOT NULL REFERENCES iam.users(id),
  created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX stock_movements_item ON inventory.stock_movements (warehouse_id, item_id, posting_date);

CREATE TABLE inventory.material_requisitions (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  doc_no         text NOT NULL UNIQUE,
  project_id     uuid NOT NULL REFERENCES project.projects(id),
  wbs_id         uuid NOT NULL REFERENCES project.wbs_codes(id),
  from_warehouse uuid NOT NULL REFERENCES inventory.warehouses(id),
  total_cost     numeric(18,2) NOT NULL CHECK (total_cost >= 0),
  over_budget    boolean NOT NULL DEFAULT false,
  status         text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED_RESERVED','SHIPPED','RECEIVED','DISCREPANCY_ON_HOLD','AUTO_RELEASED','CANCELLED')),
  approved_at    timestamptz,
  created_by     uuid NOT NULL REFERENCES iam.users(id),
  created_at     timestamptz NOT NULL DEFAULT now(),
  version        integer NOT NULL DEFAULT 1
);

CREATE TABLE inventory.mr_lines (
  id      uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  mr_id   uuid NOT NULL REFERENCES inventory.material_requisitions(id),
  line_no integer NOT NULL,
  item_id uuid NOT NULL REFERENCES inventory.items(id),
  qty     numeric(18,4) NOT NULL CHECK (qty > 0),
  UNIQUE (mr_id, line_no)
);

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
  FOREIGN KEY (warehouse_id, item_id) REFERENCES inventory.stock_balances(warehouse_id, item_id)
);
CREATE INDEX stock_reservations_expiry ON inventory.stock_reservations (expires_at) WHERE status = 'ACTIVE';
COMMENT ON COLUMN inventory.stock_reservations.committed_amount IS 'ยอด Committed ที่บันทึกตอนจอง ใช้ปล่อยคืนให้ตรงกันแม้ต้นทุนเฉลี่ยเปลี่ยนก่อน Ship';

CREATE TABLE inventory.stock_transfer_orders (
  id                  uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  doc_no              text NOT NULL UNIQUE,
  kind                text NOT NULL CHECK (kind IN ('HQ_TO_SITE','SITE_TO_SITE','SITE_TO_HQ')),
  stock_movement_type text NOT NULL CHECK (stock_movement_type IN ('CONSUMABLE','REUSABLE')),
  mr_id               uuid REFERENCES inventory.material_requisitions(id),
  from_warehouse      uuid NOT NULL REFERENCES inventory.warehouses(id),
  to_warehouse        uuid NOT NULL REFERENCES inventory.warehouses(id),
  from_wbs_id         uuid REFERENCES project.wbs_codes(id),
  to_wbs_id           uuid REFERENCES project.wbs_codes(id),
  freight_amount      numeric(18,2) NOT NULL DEFAULT 0 CHECK (freight_amount >= 0),
  condition_inspection_id uuid,
  status              text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED','IN_TRANSIT','RECEIVED','DISCREPANCY_ON_HOLD','CANCELLED')),
  shipped_by          uuid REFERENCES iam.users(id),
  shipped_at          timestamptz,
  received_by         uuid REFERENCES iam.users(id),
  received_at         timestamptz,
  created_by          uuid NOT NULL REFERENCES iam.users(id),
  created_at          timestamptz NOT NULL DEFAULT now(),
  version             integer NOT NULL DEFAULT 1,
  CHECK (from_warehouse <> to_warehouse),
  CHECK (kind <> 'HQ_TO_SITE' OR stock_movement_type = 'REUSABLE' OR mr_id IS NOT NULL),
  CHECK (kind <> 'SITE_TO_HQ' OR status IN ('DRAFT','CANCELLED') OR condition_inspection_id IS NOT NULL)
);
COMMENT ON COLUMN inventory.stock_transfer_orders.stock_movement_type IS 'O2: REUSABLE เข้าทะเบียนอุปกรณ์และคิดค่าเช่า ไม่ผ่านถัง Committed/Uninstalled';
COMMENT ON COLUMN inventory.stock_transfer_orders.condition_inspection_id IS 'ผลประเมินสภาพจาก QC บังคับก่อนส่งคืนเข้าคลัง HQ';

CREATE TABLE inventory.sto_lines (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  sto_id       uuid NOT NULL REFERENCES inventory.stock_transfer_orders(id),
  line_no      integer NOT NULL,
  item_id      uuid NOT NULL REFERENCES inventory.items(id),
  qty          numeric(18,4) NOT NULL CHECK (qty > 0),
  received_qty numeric(18,4) CHECK (received_qty >= 0),
  material_value numeric(18,2),
  freight_share  numeric(18,2),
  UNIQUE (sto_id, line_no),
  CHECK (received_qty IS NULL OR received_qty <= qty)
);

CREATE TABLE inventory.transfer_discrepancies (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  sto_line_id  uuid NOT NULL UNIQUE REFERENCES inventory.sto_lines(id),
  missing_qty  numeric(18,4) NOT NULL CHECK (missing_qty > 0),
  value        numeric(18,2) NOT NULL,
  adjustment_id uuid,
  resolved_at  timestamptz
);

CREATE TABLE inventory.material_issues (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  doc_no        text NOT NULL UNIQUE,
  project_id    uuid NOT NULL REFERENCES project.projects(id),
  warehouse_id  uuid NOT NULL REFERENCES inventory.warehouses(id),
  wbs_id        uuid NOT NULL REFERENCES project.wbs_codes(id),
  document_date date NOT NULL,
  posting_date  date NOT NULL,
  issued_by     uuid NOT NULL REFERENCES iam.users(id),
  issued_to     text NOT NULL,
  created_at    timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE inventory.material_issue_lines (
  id        uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  issue_id  uuid NOT NULL REFERENCES inventory.material_issues(id),
  item_id   uuid NOT NULL REFERENCES inventory.items(id),
  qty       numeric(18,4) NOT NULL CHECK (qty > 0),
  value     numeric(18,2) NOT NULL,
  UNIQUE (issue_id, item_id)
);

CREATE TABLE inventory.stock_counts (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  doc_no       text NOT NULL UNIQUE,
  warehouse_id uuid NOT NULL REFERENCES inventory.warehouses(id),
  count_date   date NOT NULL,
  counter_id   uuid NOT NULL REFERENCES iam.users(id),
  witness_id   uuid NOT NULL REFERENCES iam.users(id),
  status       text NOT NULL DEFAULT 'COUNTING' CHECK (status IN ('COUNTING','SUBMITTED','RECONCILED')),
  CHECK (counter_id <> witness_id)
);
COMMENT ON COLUMN inventory.stock_counts.witness_id IS 'บัญชีหรือ Internal Audit ที่ร่วมตรวจนับ';

CREATE TABLE inventory.stock_count_lines (
  count_id    uuid NOT NULL REFERENCES inventory.stock_counts(id),
  item_id     uuid NOT NULL REFERENCES inventory.items(id),
  system_qty  numeric(18,4) NOT NULL,
  counted_qty numeric(18,4) CHECK (counted_qty >= 0),
  PRIMARY KEY (count_id, item_id)
);
COMMENT ON COLUMN inventory.stock_count_lines.system_qty IS 'Blind count: API ห้ามส่งค่านี้ก่อนสถานะ SUBMITTED';

CREATE TABLE inventory.stock_adjustments (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  doc_no        text NOT NULL UNIQUE,
  kind          text NOT NULL CHECK (kind IN ('WRITE_OFF_SITE','WRITE_OFF_HQ','WRITE_DOWN','WRITE_DOWN_REVERSAL')),
  warehouse_id  uuid NOT NULL REFERENCES inventory.warehouses(id),
  item_id       uuid NOT NULL REFERENCES inventory.items(id),
  qty           numeric(18,4) NOT NULL DEFAULT 0 CHECK (qty >= 0),
  amount        numeric(18,2) NOT NULL CHECK (amount > 0),
  count_id      uuid REFERENCES inventory.stock_counts(id),
  reason        text NOT NULL,
  document_date date NOT NULL,
  posting_date  date,
  status        text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED')),
  created_by    uuid NOT NULL REFERENCES iam.users(id),
  created_at    timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE inventory.transfer_discrepancies ADD FOREIGN KEY (adjustment_id) REFERENCES inventory.stock_adjustments(id);

CREATE TABLE inventory.equipment_rental_rates (
  id             uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  item_id        uuid NOT NULL REFERENCES inventory.items(id),
  rate_per_day   numeric(18,4) NOT NULL CHECK (rate_per_day > 0),
  depreciation   numeric(18,4) NOT NULL,
  maintenance    numeric(18,4) NOT NULL,
  effective_from date NOT NULL,
  approved_by    uuid REFERENCES iam.users(id),
  UNIQUE (item_id, effective_from),
  CHECK (rate_per_day = depreciation + maintenance)
);
COMMENT ON TABLE inventory.equipment_rental_rates IS 'FR-6.2: อัตราฐานต้นทุน ค่าเสื่อม + ซ่อมบำรุง ไม่บวกกำไร';

CREATE TABLE inventory.equipment_holdings (
  id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  item_id       uuid NOT NULL REFERENCES inventory.items(id),
  project_id    uuid NOT NULL REFERENCES project.projects(id),
  wbs_id        uuid NOT NULL REFERENCES project.wbs_codes(id),
  out_sto_id    uuid NOT NULL REFERENCES inventory.stock_transfer_orders(id),
  return_sto_id uuid REFERENCES inventory.stock_transfer_orders(id),
  qty           numeric(18,4) NOT NULL CHECK (qty > 0),
  on_site_from  date NOT NULL,
  returned_on   date,
  charged_until date NOT NULL,
  CHECK (returned_on IS NULL OR returned_on >= on_site_from)
);
CREATE INDEX equipment_holdings_open ON inventory.equipment_holdings (project_id, item_id) WHERE returned_on IS NULL;
COMMENT ON TABLE inventory.equipment_holdings IS 'ทะเบียนคุมรายไซต์ คืนบางส่วนให้แยกแถว charged_until คือวันสุดท้ายที่คิดค่าเช่าแล้ว';

CREATE TABLE inventory.equipment_losses (
  id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  holding_id   uuid NOT NULL REFERENCES inventory.equipment_holdings(id),
  kind         text NOT NULL CHECK (kind IN ('DAMAGED','LOST')),
  qty          numeric(18,4) NOT NULL CHECK (qty > 0),
  amount       numeric(18,2) NOT NULL CHECK (amount > 0),
  status       text NOT NULL DEFAULT 'DRAFT' CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','APPROVED')),
  created_by   uuid NOT NULL REFERENCES iam.users(id),
  created_at   timestamptz NOT NULL DEFAULT now()
);
-- +goose StatementEnd

-- +goose Down
DROP TABLE inventory.equipment_losses, inventory.equipment_holdings, inventory.equipment_rental_rates, inventory.transfer_discrepancies,
  inventory.stock_adjustments, inventory.stock_count_lines, inventory.stock_counts, inventory.material_issue_lines, inventory.material_issues,
  inventory.sto_lines, inventory.stock_transfer_orders, inventory.stock_reservations, inventory.mr_lines, inventory.material_requisitions,
  inventory.stock_movements, inventory.stock_balances,
  procurement.gr_exceptions, procurement.gr_lines, procurement.goods_receipts, procurement.po_revisions, procurement.po_lines,
  procurement.purchase_orders, procurement.quotations, procurement.pr_lines, procurement.purchase_requisitions,
  procurement.vendor_bank_accounts, procurement.vendors, inventory.warehouses;
ALTER TABLE cost.boq_lines DROP CONSTRAINT boq_lines_item_id_fkey;
DROP TABLE inventory.items;
