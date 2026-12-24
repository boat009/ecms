-- งานที่กำลังรออนุมัติ ให้ลองกดได้ทันทีหลังติดตั้ง แยกจาก dev.sql เพราะเทสต์ต้องเริ่มจากกล่องอนุมัติว่าง
BEGIN;
UPDATE project.daily_reports SET status = 'PENDING_L1_APPROVAL' WHERE doc_no = 'DR-2026-00005';
WITH q AS (
  INSERT INTO core.approval_requests (doc_type, doc_id, doc_no, round, title, project_id, amount, routed_amount, rule_id, created_by)
  SELECT 'DAILY_REPORT', '82000000-0000-0000-0000-000000000005', 'DR-2026-00005', 1, 'รายงานประจำวันที่ 2026-12-22', '30000000-0000-0000-0000-000000000001', 0, 0, id, '10000000-0000-0000-0000-000000000014'
  FROM core.toa_rules WHERE doc_type = 'DAILY_REPORT' RETURNING id)
INSERT INTO core.approval_slots (request_id, step_no, role_code, assigned_to, activated_at) SELECT id, 1, 'PM', '10000000-0000-0000-0000-000000000006', now() FROM q;

-- สัญญาผู้รับเหมาช่วงที่อนุมัติแล้ว มีผลตรวจ QC พร้อมใช้เบิกงวดแรก
INSERT INTO subcon.contracts (id, doc_no, project_id, vendor_id, scope, total_amount, advance_pct, retention_pct, warranty_until, status, created_by, created_at) VALUES
  ('a0000000-0000-0000-0000-000000000001', 'SC-2026-00001', '30000000-0000-0000-0000-000000000001', '70000000-0000-0000-0000-000000000002', 'ปูกระเบื้องแกรนิตโต้ชั้น 1-3 พร้อมยาแนว', 400000, 10, 5, '2028-08-31', 'APPROVED', '10000000-0000-0000-0000-000000000018', '2026-11-20 10:00+07');
INSERT INTO subcon.contract_lines (contract_id, line_no, wbs_id, description, amount) VALUES
  ('a0000000-0000-0000-0000-000000000001', 1, '20000000-0000-0000-0000-000000000003', 'ปูกระเบื้องพื้นชั้น 1-2', 250000),
  ('a0000000-0000-0000-0000-000000000001', 2, '20000000-0000-0000-0000-000000000003', 'ปูกระเบื้องพื้นชั้น 3 และห้องน้ำ', 150000);
INSERT INTO subcon.contract_commitments VALUES ('a0000000-0000-0000-0000-000000000001', '20000000-0000-0000-0000-000000000003', 400000);
UPDATE cost.project_budgets SET committed = committed + 400000 WHERE project_id = '30000000-0000-0000-0000-000000000001' AND wbs_id = '20000000-0000-0000-0000-000000000003';
INSERT INTO cost.budget_ledger (project_id, wbs_id, event, source_type, source_id, delta_committed, document_date, posting_date, created_by) VALUES
  ('30000000-0000-0000-0000-000000000001', '20000000-0000-0000-0000-000000000003', 'COMMIT:0', 'SUBCON_CONTRACT', 'a0000000-0000-0000-0000-000000000001', 400000, '2026-11-24', '2026-11-24', '10000000-0000-0000-0000-000000000012');

INSERT INTO site.inspection_requests (id, doc_no, project_id, purpose, contract_id, wbs_id, description, result, note, status, inspected_by, inspected_at, created_by, created_at) VALUES
  ('a1000000-0000-0000-0000-000000000001', 'IR-2026-00001', '30000000-0000-0000-0000-000000000001', 'SUBCON_WORK', 'a0000000-0000-0000-0000-000000000001', NULL, 'ปูกระเบื้องพื้นชั้น 1 โซน A-C', 'PASSED', '', 'QC_PASSED', '10000000-0000-0000-0000-000000000021', '2026-12-19 14:00+07', '10000000-0000-0000-0000-000000000021', '2026-12-19 14:00+07'),
  ('a1000000-0000-0000-0000-000000000002', 'IR-2026-00002', '30000000-0000-0000-0000-000000000001', 'MATERIAL_SPEC', NULL, '20000000-0000-0000-0000-000000000003', 'กระเบื้องแกรนิตโต้ล็อต 3', 'FAILED', 'เฉดสีไม่ตรงกับตัวอย่างที่อนุมัติ 24 กล่อง', 'NCR_OPEN', '10000000-0000-0000-0000-000000000021', '2026-12-21 10:30+07', '10000000-0000-0000-0000-000000000021', '2026-12-21 10:30+07');
INSERT INTO site.ncrs (inspection_id, description, opened_at) VALUES ('a1000000-0000-0000-0000-000000000002', 'เฉดสีไม่ตรงกับตัวอย่างที่อนุมัติ 24 กล่อง', '2026-12-21 15:00+07');
INSERT INTO site.safety_reports (id, doc_no, project_id, report_date, location, risk_level, finding, action_taken, status, resolved_by, resolved_at, created_by, created_at) VALUES
  ('a2000000-0000-0000-0000-000000000001', 'SF-2026-00001', '30000000-0000-0000-0000-000000000001', '2026-12-18', 'ลานเก็บวัสดุ', 'MEDIUM', 'กองเหล็กเส้นไม่มีหมอนรอง', 'วางหมอนไม้และกั้นแนวแล้ว', 'RESOLVED', '10000000-0000-0000-0000-000000000022', '2026-12-19 09:00+07', '10000000-0000-0000-0000-000000000022', '2026-12-18 16:00+07'),
  ('a2000000-0000-0000-0000-000000000002', 'SF-2026-00002', '30000000-0000-0000-0000-000000000001', '2026-12-22', 'นั่งร้านชั้น 4 โซน B', 'HIGH', 'ไม่มีราวกันตกช่วงบันไดขึ้นนั่งร้าน', NULL, 'OPEN', NULL, NULL, '10000000-0000-0000-0000-000000000022', '2026-12-22 11:00+07');

-- งานเพิ่มที่อนุมัติภายในแล้ว รอลูกค้าตอบ
INSERT INTO cost.variation_orders (id, doc_no, project_id, kind, reason, selling_amount, delivery_days, status, created_by, created_at) VALUES
  ('a3000000-0000-0000-0000-000000000001', 'VO-2026-00001', '30000000-0000-0000-0000-000000000002', 'ADDITION', 'ลูกค้าขอเพิ่มฐานเครื่องจักรในโกดัง', 180000, 0, 'SUBMITTED_TO_CLIENT', '10000000-0000-0000-0000-000000000018', '2026-12-15 09:00+07');
INSERT INTO cost.vo_lines (vo_id, line_no, wbs_id, description, selling_delta, control_delta) VALUES
  ('a3000000-0000-0000-0000-000000000001', 1, '20000000-0000-0000-0000-000000000001', 'ฐานเครื่องจักรคอนกรีตเสริมเหล็ก 2 จุด', 180000, 150000);

INSERT INTO site.timesheets (id, doc_no, project_id, work_date, status, created_by, created_at) VALUES
  ('a4000000-0000-0000-0000-000000000001', 'TS-2026-00001', '30000000-0000-0000-0000-000000000001', '2026-12-22', 'DRAFT', '10000000-0000-0000-0000-000000000020', '2026-12-22 18:00+07');
INSERT INTO site.timesheet_lines (timesheet_id, worker_id, wbs_id, hours) VALUES
  ('a4000000-0000-0000-0000-000000000001', '90000000-0000-0000-0000-000000000001', '20000000-0000-0000-0000-000000000001', 8),
  ('a4000000-0000-0000-0000-000000000001', '90000000-0000-0000-0000-000000000002', '20000000-0000-0000-0000-000000000001', 8),
  ('a4000000-0000-0000-0000-000000000001', '90000000-0000-0000-0000-000000000003', '20000000-0000-0000-0000-000000000001', 4);

-- แบบเหล็ก 100 ตร.ม. อยู่ที่ไซต์ตั้งแต่ 8 ธ.ค. worker จะคิดค่าเช่าให้เองเมื่อเริ่มทำงาน
INSERT INTO inventory.stock_transfer_orders (id, doc_no, kind, stock_movement_type, from_warehouse, to_warehouse, to_wbs_id, planned_return_on, reason, status, shipped_by, shipped_at, received_by, received_at, created_by, created_at)
SELECT 'a5000000-0000-0000-0000-000000000001', 'EQ-2026-00001', 'HQ_TO_SITE', 'REUSABLE', h.id, w.id, '20000000-0000-0000-0000-000000000001', '2027-01-15', 'หล่อผนังและเสาชั้น 4', 'RECEIVED',
  '10000000-0000-0000-0000-000000000024', '2026-12-07 09:00+07', '10000000-0000-0000-0000-000000000015', '2026-12-08 10:00+07', '10000000-0000-0000-0000-000000000014', '2026-12-04 09:00+07'
FROM inventory.warehouses h, inventory.warehouses w WHERE h.kind = 'HQ' AND w.kind = 'SITE' AND w.project_id = '30000000-0000-0000-0000-000000000001';
INSERT INTO inventory.sto_lines (sto_id, line_no, item_id, qty, received_qty, material_value, freight_share, received_value) VALUES
  ('a5000000-0000-0000-0000-000000000001', 1, '40000000-0000-0000-0000-000000000004', 100, 100, 100000, 0, 100000);
INSERT INTO inventory.stock_movements (warehouse_id, item_id, movement_type, qty, value, source_type, source_id, document_date, posting_date, created_by)
SELECT w.id, '40000000-0000-0000-0000-000000000004', m.kind, m.sign * 100, m.sign * 100000, 'STO', 'a5000000-0000-0000-0000-000000000001', m.day, m.day, m.by::uuid
FROM (VALUES ('HQ', 'SHIP_OUT', -1, date '2026-12-07', '10000000-0000-0000-0000-000000000024'), ('IN_TRANSIT', 'TRANSIT_IN', 1, '2026-12-07', '10000000-0000-0000-0000-000000000024'),
  ('IN_TRANSIT', 'TRANSIT_OUT', -1, '2026-12-08', '10000000-0000-0000-0000-000000000015')) AS m(house, kind, sign, day, by) JOIN inventory.warehouses w ON w.kind = m.house;
UPDATE inventory.stock_balances SET on_hand = 400, total_value = 400000 WHERE item_id = '40000000-0000-0000-0000-000000000004';
INSERT INTO inventory.equipment_holdings (item_id, project_id, wbs_id, out_sto_id, qty, book_value, on_site_from, charged_until) VALUES
  ('40000000-0000-0000-0000-000000000004', '30000000-0000-0000-0000-000000000001', '20000000-0000-0000-0000-000000000001', 'a5000000-0000-0000-0000-000000000001', 100, 100000, '2026-12-08', '2026-12-08');

-- วงเงินสดย่อยของโครงการ A และบิลเงินล่วงหน้าของโครงการ B ที่เกินกำหนดรับชำระ
INSERT INTO finance.petty_cash_funds (id, project_id, custodian_id, imprest_limit, balance) VALUES
  ('a6000000-0000-0000-0000-000000000001', '30000000-0000-0000-0000-000000000001', '10000000-0000-0000-0000-000000000023', 20000, 20000);
INSERT INTO finance.petty_cash_vouchers (id, doc_no, fund_id, project_id, kind, wbs_id, payee, category, amount, document_date, created_by, created_at) VALUES
  ('a6100000-0000-0000-0000-000000000001', 'PC-2026-00001', 'a6000000-0000-0000-0000-000000000001', '30000000-0000-0000-0000-000000000001', 'EXPENSE', '20000000-0000-0000-0000-000000000003', 'ร้านวัสดุภัณฑ์ (ตัวอย่าง)', 'MATERIAL', 1850, '2026-12-22', '10000000-0000-0000-0000-000000000023', '2026-12-22 17:00+07');
INSERT INTO finance.ar_billings (id, doc_no, project_id, contract_id, kind, description, gross_amount, vat_rate, vat_amount, document_date, posting_date, due_date, status, created_by, created_at) VALUES
  ('a7000000-0000-0000-0000-000000000001', 'BL-2026-00001', '30000000-0000-0000-0000-000000000002', '60000000-0000-0000-0000-000000000001', 'ADVANCE', 'เงินล่วงหน้าตามสัญญา', 350000, 7, 24500, '2026-10-20', '2026-10-20', '2026-11-19', 'APPROVED', '10000000-0000-0000-0000-000000000025', '2026-10-20 10:00+07');
INSERT INTO core.document_sequences (prefix, year, last_no) VALUES ('SC', 2026, 1), ('IR', 2026, 2), ('SF', 2026, 2), ('VO', 2026, 1), ('TS', 2026, 1), ('EQ', 2026, 1), ('PC', 2026, 1), ('BL', 2026, 1);

-- รหัสบัญชีสมมติของเครื่องพัฒนา รหัสเดียวกันต่อชื่อบัญชีเดียวกัน ของจริงฝ่ายบัญชีกำหนดเองตามผัง ERP
UPDATE finance.coa_mappings m SET account_code = c.code
FROM (SELECT description, (1000 + 10 * row_number() OVER (ORDER BY description))::text AS code FROM finance.coa_mappings GROUP BY description) c
WHERE c.description = m.description;
COMMIT;
