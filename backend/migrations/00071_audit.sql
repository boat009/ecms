-- +goose Up
-- +goose StatementBegin

-- ---------------------------------------------------------------- Audit Log (NFR-3.1)
-- แยกข้อความที่ใช้คำนวณ hash ออกมา เพื่อส่งไปกับสำเนา WORM ผู้ตรวจสอบจึงคำนวณ hash ซ้ำได้โดยไม่ต้องใช้ฐานข้อมูล
CREATE FUNCTION core.audit_payload(r core.audit_log) RETURNS text LANGUAGE sql STABLE AS $$
  SELECT jsonb_build_array(r.seq, extract(epoch FROM r.occurred_at), r.actor_id, r.action, r.entity_type, r.entity_id, r.detail, r.request_id)::text
$$;
CREATE OR REPLACE FUNCTION core.audit_hash(r core.audit_log) RETURNS bytea LANGUAGE sql STABLE AS $$
  SELECT sha256(r.prev_hash || convert_to(core.audit_payload(r), 'UTF8'))
$$;

CREATE INDEX audit_log_occurred ON core.audit_log (occurred_at);
CREATE INDEX audit_log_actor ON core.audit_log (actor_id, seq);
CREATE INDEX audit_log_denied ON core.audit_log (occurred_at) WHERE action = 'DENIED';

CREATE TABLE core.audit_checks (
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  checked_at timestamptz NOT NULL DEFAULT now(),
  entries    bigint NOT NULL,
  problem    text CHECK (problem IN ('CHAIN_BROKEN','COPY_MISMATCH','COPY_FAILED')),
  broken_seq bigint,
  detail     text,
  copied_to  bigint NOT NULL DEFAULT 0,
  copied_at  timestamptz
);
COMMENT ON TABLE core.audit_checks IS 'ผลตรวจ Hash Chain และสำเนา WORM ทุกครั้งที่ worker ตรวจ';
COMMENT ON COLUMN core.audit_checks.broken_seq IS 'รายการแรกที่ถูกแก้หรือหาย ว่างเมื่อไม่พบปัญหาในข้อมูล';
COMMENT ON COLUMN core.audit_checks.copied_to IS 'รายการล่าสุดที่มีสำเนาซึ่งตรงกับฐานข้อมูล';
COMMENT ON COLUMN core.audit_checks.copied_at IS 'เวลาที่ติดต่อที่เก็บสำเนาได้ครบล่าสุด';
GRANT SELECT, INSERT ON core.audit_checks TO ecms_app;
CREATE TRIGGER append_only BEFORE UPDATE OR DELETE OR TRUNCATE ON core.audit_checks FOR EACH STATEMENT EXECUTE FUNCTION core.forbid_change();

-- ---------------------------------------------------------------- เอกสารทุกชนิดในรูปแบบเดียว
-- security_invoker ทำให้ Row-Level Security ของตารางต้นทางยังกรองตามผู้ใช้ที่เรียก
CREATE VIEW core.documents WITH (security_invoker = true) AS
  SELECT CASE kind WHEN 'SITE' THEN 'SITE_PR' ELSE 'HQ_PR' END AS doc_type, id, doc_no, purpose AS title, project_id, status, created_by, created_at FROM procurement.purchase_requisitions
  UNION ALL SELECT CASE WHEN o.is_single_source THEN 'PO_SINGLE_SOURCE' ELSE 'PO' END, o.id, o.doc_no, v.name, o.project_id, o.status, o.created_by, o.created_at
    FROM procurement.purchase_orders o JOIN procurement.vendors v ON v.id = o.vendor_id
  UNION ALL SELECT 'GR', id, coalesce(doc_no, ''), 'ใบส่งของ ' || delivery_note_no, project_id, status, received_by, created_at FROM procurement.goods_receipts
  UNION ALL SELECT 'VENDOR', id, code, name, NULL, status, coalesce(requested_by, created_by), created_at FROM procurement.vendors
  UNION ALL SELECT 'ITEM', id, code, name, NULL, status, created_by, created_at FROM inventory.items
  UNION ALL SELECT 'MR', id, doc_no, purpose, project_id, status, created_by, created_at FROM inventory.material_requisitions
  UNION ALL SELECT CASE WHEN t.stock_movement_type = 'REUSABLE' THEN 'EQUIPMENT_REQUEST' WHEN t.kind = 'HQ_TO_SITE' THEN 'STO' WHEN t.kind = 'SITE_TO_SITE' THEN 'SITE_TO_SITE' ELSE 'CONSUMABLE_RETURN' END,
      t.id, t.doc_no, f.name || ' ไป ' || d.name, coalesce(d.project_id, f.project_id), t.status, t.created_by, t.created_at
    FROM inventory.stock_transfer_orders t JOIN inventory.warehouses f ON f.id = t.from_warehouse JOIN inventory.warehouses d ON d.id = t.to_warehouse
  UNION ALL SELECT 'STOCK_COUNT', c.id, c.doc_no, w.name, w.project_id, c.status, c.created_by, c.count_date::timestamptz FROM inventory.stock_counts c JOIN inventory.warehouses w ON w.id = c.warehouse_id
  UNION ALL SELECT CASE WHEN a.kind LIKE 'WRITE_OFF%' THEN 'WRITE_OFF' ELSE 'WRITE_DOWN' END, a.id, a.doc_no, a.reason, w.project_id, a.status, a.created_by, a.created_at
    FROM inventory.stock_adjustments a JOIN inventory.warehouses w ON w.id = a.warehouse_id
  UNION ALL SELECT 'EQUIPMENT_LOSS', id, doc_no, reason, project_id, status, created_by, created_at FROM inventory.equipment_losses
  UNION ALL SELECT 'RENTAL_RATE', r.id, r.doc_no, i.name, NULL, r.status, r.created_by, r.created_at FROM inventory.equipment_rental_rates r JOIN inventory.items i ON i.id = r.item_id
  UNION ALL SELECT 'CLIENT_CONTRACT', c.id, c.contract_no, p.name, c.project_id, c.status, c.created_by, c.created_at FROM project.client_contracts c JOIN project.projects p ON p.id = c.project_id
  UNION ALL SELECT 'REBASELINE', b.id, 'PLAN-' || p.code || '-R' || b.revision, b.reason, b.project_id, b.status, b.created_by, b.created_at FROM project.schedule_baselines b JOIN project.projects p ON p.id = b.project_id
  UNION ALL SELECT 'DAILY_REPORT', id, doc_no, 'รายงานวันที่ ' || to_char(report_date, 'DD/MM/YYYY'), project_id, status, created_by, created_at FROM project.daily_reports
  UNION ALL SELECT 'BOQ', b.id, 'BOQ-' || p.code || '-R' || b.revision, p.name, b.project_id, b.status, b.created_by, b.created_at FROM cost.boqs b JOIN project.projects p ON p.id = b.project_id
  UNION ALL SELECT 'BUDGET_TRANSFER', id, doc_no, reason, from_project_id, status, created_by, created_at FROM cost.budget_transfers
  UNION ALL SELECT 'EAC', e.id, e.doc_no, 'ประมาณการต้นทุน ' || p.name, e.project_id, e.status, e.created_by, e.created_at FROM cost.eac_reviews e JOIN project.projects p ON p.id = e.project_id
  UNION ALL SELECT 'HQ_INVENTORY_BUDGET', id, 'HQB-' || year, 'งบคลังกลางปี ' || year, NULL, status, created_by, created_at FROM cost.hq_inventory_budgets
  UNION ALL SELECT CASE kind WHEN 'REWORK' THEN 'REWORK' ELSE 'VO' END, id, doc_no, reason, project_id, status, created_by, created_at FROM cost.variation_orders
  UNION ALL SELECT 'SUBCON_CONTRACT', id, doc_no, scope, project_id, status, created_by, created_at FROM subcon.contracts
  UNION ALL SELECT 'SUBCON_IPC', i.id, i.doc_no, 'งวดที่ ' || i.period_no || ' ของ ' || c.doc_no, i.project_id, i.status, i.created_by, i.created_at FROM subcon.ipcs i JOIN subcon.contracts c ON c.id = i.contract_id
  UNION ALL SELECT 'RETENTION_RELEASE', r.id, r.doc_no, 'คืนเงินประกันผลงานของ ' || c.doc_no, r.project_id, r.status, r.created_by, r.created_at FROM subcon.retention_releases r JOIN subcon.contracts c ON c.id = r.contract_id
  UNION ALL SELECT 'INSPECTION', id, doc_no, description, project_id, status, created_by, created_at FROM site.inspection_requests
  UNION ALL SELECT 'SAFETY_REPORT', id, doc_no, finding, project_id, status, created_by, created_at FROM site.safety_reports
  UNION ALL SELECT 'TIMESHEET', id, doc_no, 'ลงเวลาวันที่ ' || to_char(work_date, 'DD/MM/YYYY'), project_id, status, created_by, created_at FROM site.timesheets
  UNION ALL SELECT 'AP_INVOICE', i.id, i.invoice_no, v.name, i.project_id, i.match_status, i.created_by, i.created_at FROM finance.ap_invoices i JOIN procurement.vendors v ON v.id = i.vendor_id
  UNION ALL SELECT 'AP_PAYMENT', p.id, p.doc_no, v.name, NULL, p.status, p.created_by, p.created_at FROM finance.ap_payments p JOIN procurement.vendors v ON v.id = p.vendor_id
  UNION ALL SELECT 'AR_BILLING', id, doc_no, description, project_id, status, created_by, created_at FROM finance.ar_billings
  UNION ALL SELECT 'PETTY_CASH', id, doc_no, coalesce(payee, 'เบิกชดเชยวงเงิน'), project_id, status, created_by, created_at FROM finance.petty_cash_vouchers
  UNION ALL SELECT 'ONEROUS_PROVISION', o.id, o.doc_no, p.name, o.project_id, o.status, o.created_by, o.created_at FROM finance.onerous_provisions o JOIN project.projects p ON p.id = o.project_id
  UNION ALL SELECT 'OPENING_BALANCE', id, doc_no, 'ยอดยกมา ณ ' || to_char(as_of, 'DD/MM/YYYY'), project_id, status, created_by, created_at FROM finance.opening_balances
  UNION ALL SELECT 'PERIOD_REOPEN', id, to_char(period, 'YYYY-MM'), reason, NULL, status, created_by, created_at FROM finance.period_reopens
  UNION ALL SELECT 'CONTROL_PARAMETER', id, doc_no, reason, NULL, status, created_by, created_at FROM core.parameter_changes
  UNION ALL SELECT 'TOA_VERSION', doc_id, doc_no, name, NULL, status, created_by, created_at FROM core.toa_versions;
COMMENT ON VIEW core.documents IS 'เอกสารทุกชนิด ใช้หาเลขที่จาก id และแสดงหน้าเอกสารของฉัน ชนิดเอกสารใหม่ต้องเพิ่มที่นี่';
GRANT SELECT ON core.documents TO ecms_app;

-- ---------------------------------------------------------------- สิทธิ์ (SRS 4.1 ไม่มีคอลัมน์ของหน้าเหล่านี้)
INSERT INTO iam.role_permissions (role_code, resource, action)
SELECT unnest(ARRAY['MD','CFO','INTERNAL_AUDIT','SYSTEM_ADMIN']), 'audit_log', 'READ'
UNION ALL SELECT unnest(ARRAY['MD','CFO','INTERNAL_AUDIT','SYSTEM_ADMIN','ACCOUNTING_MANAGER']), 'sod', 'READ';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DELETE FROM iam.role_permissions WHERE resource IN ('audit_log','sod');
DROP VIEW core.documents;
DROP TABLE core.audit_checks;
DROP INDEX core.audit_log_denied, core.audit_log_actor, core.audit_log_occurred;
CREATE OR REPLACE FUNCTION core.audit_hash(r core.audit_log) RETURNS bytea LANGUAGE sql STABLE AS $$
  SELECT sha256(r.prev_hash || convert_to(jsonb_build_array(
    r.seq, extract(epoch FROM r.occurred_at), r.actor_id, r.action, r.entity_type, r.entity_id, r.detail, r.request_id)::text, 'UTF8'))
$$;
DROP FUNCTION core.audit_payload;
-- +goose StatementEnd
