-- ข้อมูลสมมติทั้งหมด ชื่อคนและโครงการไม่ใช่ข้อมูลจริง
BEGIN;
INSERT INTO iam.users (id, employee_id, email, display_name) VALUES
  ('10000000-0000-0000-0000-000000000001', 'E001', 'md@example.com',         'ธีรพงศ์ วัฒนกิจ'),
  ('10000000-0000-0000-0000-000000000002', 'E002', 'comd@example.com',       'อรอนงค์ วัฒนกิจ'),
  ('10000000-0000-0000-0000-000000000003', 'E003', 'cfo@example.com',        'ศิริพร ตั้งมั่น'),
  ('10000000-0000-0000-0000-000000000004', 'E004', 'senior-pm@example.com',  'วิชัย เรืองเดช'),
  ('10000000-0000-0000-0000-000000000005', 'E005', 'senior-pm2@example.com', 'นภา สุขเกษม'),
  ('10000000-0000-0000-0000-000000000006', 'E006', 'pm@example.com',         'กิตติ ชัยวงศ์'),
  ('10000000-0000-0000-0000-000000000007', 'E007', 'pm2@example.com',        'มาลี ภูผา'),
  ('10000000-0000-0000-0000-000000000008', 'E008', 'cost-mgr@example.com',   'สุรชัย มั่นคง'),
  ('10000000-0000-0000-0000-000000000009', 'E009', 'proc-mgr@example.com',   'อนุชา จัดหา'),
  ('10000000-0000-0000-0000-000000000010', 'E010', 'whs-mgr@example.com',    'ประเสริฐ คลังทอง'),
  ('10000000-0000-0000-0000-000000000011', 'E011', 'acc-mgr@example.com',    'วรรณา บัญชา'),
  ('10000000-0000-0000-0000-000000000012', 'E012', 'qs-mgr@example.com',     'ปรีชา คำนวณ'),
  ('10000000-0000-0000-0000-000000000013', 'E013', 'buyer@example.com',      'รัตนา ใจซื่อ'),
  ('10000000-0000-0000-0000-000000000014', 'E014', 'site-eng@example.com',   'สมศักดิ์ ลงพื้นที่'),
  ('10000000-0000-0000-0000-000000000015', 'E015', 'site-store@example.com', 'บุญมี เก็บของ'),
  ('10000000-0000-0000-0000-000000000016', 'E016', 'audit@example.com',      'เกรียงไกร ตรงธรรม'),
  ('10000000-0000-0000-0000-000000000017', 'E017', 'admin@example.com',      'ภาคภูมิ ไอที'),
  ('10000000-0000-0000-0000-000000000018', 'E018', 'senior-qs@example.com',  'จิราพร ถอดแบบ'),
  ('10000000-0000-0000-0000-000000000019', 'E019', 'proc-admin@example.com', 'พรทิพย์ ทะเบียน'),
  ('10000000-0000-0000-0000-000000000020', 'E020', 'foreman@example.com',    'สมหมาย คุมงาน'),
  ('10000000-0000-0000-0000-000000000021', 'E021', 'qc@example.com',         'ณัฐวุฒิ ตรวจดี'),
  ('10000000-0000-0000-0000-000000000022', 'E022', 'safety@example.com',     'ปิยะ ปลอดภัย'),
  ('10000000-0000-0000-0000-000000000023', 'E023', 'site-admin@example.com', 'ดวงใจ หน้างาน'),
  ('10000000-0000-0000-0000-000000000024', 'E024', 'whs-officer@example.com', 'ชาลี จัดเก็บ'),
  ('10000000-0000-0000-0000-000000000025', 'E025', 'accountant@example.com', 'สุภาพร ลงบัญชี'),
  ('10000000-0000-0000-0000-000000000026', 'E026', 'cost-eng@example.com',   'ธนพล คุมต้นทุน');

INSERT INTO iam.user_roles (user_id, role_code, is_primary)
SELECT u.id, r.role_code, r.is_primary FROM (VALUES
  ('E001','MD',true), ('E002','MD',false), ('E003','CFO',true), ('E004','SENIOR_PM',true), ('E005','SENIOR_PM',false),
  ('E006','PM',false), ('E007','PM',false), ('E008','COST_CONTROL_MANAGER',true), ('E009','PROCUREMENT_MANAGER',true),
  ('E010','WAREHOUSE_MANAGER',true), ('E011','ACCOUNTING_MANAGER',true), ('E012','QS_MANAGER',true), ('E013','SENIOR_BUYER',false),
  ('E014','SITE_ENGINEER',false), ('E015','SITE_STORE',false), ('E016','INTERNAL_AUDIT',false), ('E017','SYSTEM_ADMIN',false),
  ('E018','SENIOR_QS',false), ('E019','PROCUREMENT_ADMIN',false), ('E020','FOREMAN',false), ('E021','QC_ENGINEER',false), ('E022','SAFETY_OFFICER',false),
  ('E023','SITE_ADMIN',false), ('E024','WAREHOUSE_OFFICER',false), ('E025','SENIOR_ACCOUNTANT',false),
  ('E026','SENIOR_COST_ENGINEER',false)
) AS r(employee_id, role_code, is_primary) JOIN iam.users u USING (employee_id);

INSERT INTO iam.approver_alternates (role_code, user_id, alternate_id) VALUES
  ('MD',        '10000000-0000-0000-0000-000000000001', '10000000-0000-0000-0000-000000000002'),
  ('SENIOR_PM', '10000000-0000-0000-0000-000000000004', '10000000-0000-0000-0000-000000000005');

INSERT INTO project.wbs_codes (id, code, name_th) VALUES
  ('20000000-0000-0000-0000-000000000001', '03-100', 'งานโครงสร้างคอนกรีต'),
  ('20000000-0000-0000-0000-000000000002', '05-100', 'งานเหล็กเสริม'),
  ('20000000-0000-0000-0000-000000000003', '09-300', 'งานปูกระเบื้อง');

INSERT INTO project.projects (id, code, name, client_name, status, pm_id, senior_pm_id, start_date, end_date, created_by) VALUES
  ('30000000-0000-0000-0000-000000000001', 'P-2601', 'อาคารสำนักงานตัวอย่าง A', 'ลูกค้าสมมติ หนึ่ง', 'ACTIVE',
   '10000000-0000-0000-0000-000000000006', '10000000-0000-0000-0000-000000000004', '2026-06-01', '2027-08-31', '10000000-0000-0000-0000-000000000004'),
  ('30000000-0000-0000-0000-000000000002', 'P-2602', 'โกดังตัวอย่าง B', 'ลูกค้าสมมติ สอง', 'ACTIVE',
   '10000000-0000-0000-0000-000000000007', '10000000-0000-0000-0000-000000000004', '2026-09-01', '2027-04-30', '10000000-0000-0000-0000-000000000004'),
  ('30000000-0000-0000-0000-000000000003', 'P-2603', 'ศูนย์ฝึกอบรมตัวอย่าง C', 'ลูกค้าสมมติ สาม', 'READY_TO_ASSIGN',
   NULL, '10000000-0000-0000-0000-000000000004', '2027-01-15', '2027-12-31', '10000000-0000-0000-0000-000000000004');

INSERT INTO project.project_members (project_id, user_id, role_code, added_by) VALUES
  ('30000000-0000-0000-0000-000000000001', '10000000-0000-0000-0000-000000000014', 'SITE_ENGINEER', '10000000-0000-0000-0000-000000000006'),
  ('30000000-0000-0000-0000-000000000001', '10000000-0000-0000-0000-000000000015', 'SITE_STORE',    '10000000-0000-0000-0000-000000000006'),
  ('30000000-0000-0000-0000-000000000001', '10000000-0000-0000-0000-000000000021', 'QC_ENGINEER',   '10000000-0000-0000-0000-000000000006');

INSERT INTO cost.project_budgets (project_id, wbs_id, control_budget, committed, uninstalled, actual) VALUES
  ('30000000-0000-0000-0000-000000000001', '20000000-0000-0000-0000-000000000001', 5000000, 1200000, 150000, 900000),
  ('30000000-0000-0000-0000-000000000001', '20000000-0000-0000-0000-000000000002', 2000000,  900000, 200000, 890000),
  ('30000000-0000-0000-0000-000000000001', '20000000-0000-0000-0000-000000000003',  800000,       0,      0,      0),
  ('30000000-0000-0000-0000-000000000002', '20000000-0000-0000-0000-000000000001', 3000000,  500000,      0, 400000);

INSERT INTO inventory.items (id, code, name, spec, unit, item_type, reference_price, status, created_by) VALUES
  ('40000000-0000-0000-0000-000000000001', 'CEM-001', 'ปูนซีเมนต์ปอร์ตแลนด์', 'ประเภท 1 ถุง 50 กก.', 'ถุง', 'CONSUMABLE', 120, 'ACTIVE', '10000000-0000-0000-0000-000000000013'),
  ('40000000-0000-0000-0000-000000000002', 'STL-012', 'เหล็กข้ออ้อย', 'DB12 SD40 ยาว 10 ม.', 'เส้น', 'CONSUMABLE', 200, 'ACTIVE', '10000000-0000-0000-0000-000000000013'),
  ('40000000-0000-0000-0000-000000000003', 'TIL-060', 'กระเบื้องแกรนิตโต้', '60x60 ซม.', 'ตร.ม.', 'CONSUMABLE', 400, 'ACTIVE', '10000000-0000-0000-0000-000000000013');

-- BOQ ที่อนุมัติแล้วของสองโครงการแรก ยอดรวมต่อ WBS เท่ากับ Control Budget ข้างบน
INSERT INTO cost.boqs (id, project_id, status, created_by) VALUES
  ('50000000-0000-0000-0000-000000000001', '30000000-0000-0000-0000-000000000001', 'DRAFT', '10000000-0000-0000-0000-000000000018'),
  ('50000000-0000-0000-0000-000000000002', '30000000-0000-0000-0000-000000000002', 'DRAFT', '10000000-0000-0000-0000-000000000018');
INSERT INTO cost.boq_lines (boq_id, line_no, wbs_id, item_id, description, unit, qty, selling_amount, control_amount) VALUES
  ('50000000-0000-0000-0000-000000000001', 1, '20000000-0000-0000-0000-000000000001', NULL, 'คอนกรีตโครงสร้าง 240 ksc พร้อมแบบ', 'ลบ.ม.', 1000, 5900000, 5000000),
  ('50000000-0000-0000-0000-000000000001', 2, '20000000-0000-0000-0000-000000000002', '40000000-0000-0000-0000-000000000002', 'เหล็กเสริม DB12', 'เส้น', 10000, 2350000, 2000000),
  ('50000000-0000-0000-0000-000000000001', 3, '20000000-0000-0000-0000-000000000003', '40000000-0000-0000-0000-000000000003', 'ปูกระเบื้องแกรนิตโต้ 60x60', 'ตร.ม.', 2000, 960000, 800000),
  ('50000000-0000-0000-0000-000000000002', 1, '20000000-0000-0000-0000-000000000001', NULL, 'คอนกรีตโครงสร้างพร้อมแบบ', 'ลบ.ม.', 600, 3500000, 3000000);
UPDATE cost.boqs SET status = 'APPROVED_LOCKED';

INSERT INTO project.client_contracts (id, project_id, contract_no, client_tax_id, original_value, advance_pct, retention_pct, delivery_date, created_by) VALUES
  ('60000000-0000-0000-0000-000000000001', '30000000-0000-0000-0000-000000000002', 'CT-2602-DEMO', '0000000000002', 3500000, 10, 5, '2027-04-30', '10000000-0000-0000-0000-000000000004');
INSERT INTO project.payment_milestones (contract_id, seq, description, pct, due_date) VALUES
  ('60000000-0000-0000-0000-000000000001', 1, 'งานฐานรากแล้วเสร็จ', 30, '2026-11-30'),
  ('60000000-0000-0000-0000-000000000001', 2, 'งานโครงสร้างแล้วเสร็จ', 40, '2027-02-28'),
  ('60000000-0000-0000-0000-000000000001', 3, 'ส่งมอบงาน', 30, '2027-04-30');
INSERT INTO project.guarantees (contract_id, kind, bank_name, reference_no, amount, expires_on) VALUES
  ('60000000-0000-0000-0000-000000000001', 'PERFORMANCE', 'ธนาคารสมมติ', 'LG-DEMO-001', 350000, '2027-05-31');
UPDATE project.client_contracts SET status = 'APPROVED_LOCKED';

-- ไม่มีเลขบัญชี เพราะต้องเข้ารหัสด้วยกุญแจของ API ให้เพิ่มผ่านหน้าจอ
INSERT INTO procurement.vendors (id, code, name, tax_id, vendor_type, credit_days, status, created_by) VALUES
  ('70000000-0000-0000-0000-000000000001', 'V-DEMO-01', 'บริษัท วัสดุสมมติ จำกัด', '0000000000011', 'SUPPLIER', 30, 'ACTIVE', '10000000-0000-0000-0000-000000000019'),
  ('70000000-0000-0000-0000-000000000002', 'V-DEMO-02', 'หจก. ช่างสมมติ', '0000000000012', 'SUBCONTRACTOR', 15, 'ACTIVE', '10000000-0000-0000-0000-000000000019'),
  ('70000000-0000-0000-0000-000000000003', 'V-DEMO-03', 'หจก. ค้าวัสดุสมมติ', '0000000000013', 'SUPPLIER', 45, 'ACTIVE', '10000000-0000-0000-0000-000000000019');

INSERT INTO cost.hq_inventory_budgets (year, amount, status, created_by)
SELECT y, 3000000, 'APPROVED', '10000000-0000-0000-0000-000000000010' FROM (VALUES (extract(year FROM now())::int), (extract(year FROM now())::int + 1)) v(y);

-- ยอดยกมาของคลัง HQ: ปูน 500 ถุง ต้นทุนเฉลี่ย 120 บาท ตามตัวอย่างใน SRS FR-3.7
INSERT INTO inventory.stock_balances (warehouse_id, item_id, on_hand, total_value, reorder_point, reorder_qty)
SELECT w.id, v.item_id::uuid, v.qty, v.value, v.point, v.reorder FROM inventory.warehouses w, (VALUES
  ('40000000-0000-0000-0000-000000000001', 500, 60000, 200, 600),
  ('40000000-0000-0000-0000-000000000002', 300, 58500, NULL, NULL)) AS v(item_id, qty, value, point, reorder) WHERE w.kind = 'HQ';
INSERT INTO inventory.stock_movements (warehouse_id, item_id, movement_type, qty, value, source_type, source_id, document_date, posting_date, created_by)
SELECT b.warehouse_id, b.item_id, 'OPENING', b.on_hand, b.total_value, 'OPENING_BALANCE', gen_random_uuid(), date '2026-06-01', date '2026-06-01', '10000000-0000-0000-0000-000000000011'
FROM inventory.stock_balances b;

-- แผนหลักและรายงานประจำวันของ P-2601 แผนฉบับแรกถูกแทนที่ด้วยฉบับที่สอง ตัวอย่างไม่มีรูปถ่าย
INSERT INTO project.project_members (project_id, user_id, role_code, added_by) VALUES
  ('30000000-0000-0000-0000-000000000001', '10000000-0000-0000-0000-000000000020', 'FOREMAN', '10000000-0000-0000-0000-000000000006');
INSERT INTO project.schedule_tasks (id, project_id)
SELECT ('80000000-0000-0000-0000-' || lpad(n::text, 12, '0'))::uuid, '30000000-0000-0000-0000-000000000001' FROM generate_series(1, 8) n;
INSERT INTO project.schedule_baselines (id, project_id, revision, reason, status, delivery_date, created_by, created_at) VALUES
  ('81000000-0000-0000-0000-000000000001', '30000000-0000-0000-0000-000000000001', 1, 'แผนหลักฉบับแรก', 'DRAFT', '2027-08-31', '10000000-0000-0000-0000-000000000006', '2026-05-25 09:00+07');
INSERT INTO project.baseline_tasks (baseline_id, task_id, seq, wbs_id, name, weight_pct, planned_start, planned_finish, is_critical)
SELECT '81000000-0000-0000-0000-000000000001', ('80000000-0000-0000-0000-' || lpad(seq::text, 12, '0'))::uuid, seq, ('20000000-0000-0000-0000-' || lpad(wbs::text, 12, '0'))::uuid, name, weight, start, finish, critical
FROM (VALUES
  (1, 1, 'ฐานรากและเสาเข็ม',          15, date '2026-06-01', date '2026-08-31', true),
  (2, 2, 'เหล็กเสริมโครงสร้างชั้น 1-3',  12, date '2026-08-15', date '2026-10-31', false),
  (3, 1, 'คอนกรีตโครงสร้างชั้น 1-3',    20, date '2026-09-01', date '2026-12-15', true),
  (4, 2, 'เหล็กเสริมโครงสร้างชั้น 4-6',   8, date '2026-12-01', date '2027-01-31', false),
  (5, 1, 'คอนกรีตโครงสร้างชั้น 4-6',    18, date '2026-12-16', date '2027-03-31', true),
  (6, 3, 'ปูกระเบื้องชั้น 1-3',          10, date '2027-02-01', date '2027-04-30', false),
  (7, 3, 'ปูกระเบื้องชั้น 4-6',          12, date '2027-04-01', date '2027-07-15', true),
  (8, 1, 'งานภายนอกและส่งมอบ',         5, date '2027-07-16', date '2027-08-15', true)
) AS t(seq, wbs, name, weight, start, finish, critical);
INSERT INTO project.baseline_dependencies (baseline_id, predecessor_id, successor_id, kind, lag_days)
SELECT '81000000-0000-0000-0000-000000000001', ('80000000-0000-0000-0000-' || lpad(p::text, 12, '0'))::uuid, ('80000000-0000-0000-0000-' || lpad(s::text, 12, '0'))::uuid, kind, lag
FROM (VALUES (1, 3, 'FS', 0), (3, 5, 'FS', 0), (4, 5, 'SS', 5), (3, 6, 'FS', 20), (5, 7, 'FS', 0), (7, 8, 'FS', 0)) AS d(p, s, kind, lag);
UPDATE project.schedule_baselines SET status = 'ACTIVE', approved_at = '2026-05-28 10:00+07';
INSERT INTO project.schedule_baselines (id, project_id, revision, reason, status, delivery_date, created_by, created_at) VALUES
  ('81000000-0000-0000-0000-000000000002', '30000000-0000-0000-0000-000000000001', 2, 'ฝนตกหนักเดือนกันยายน เลื่อนงานปูกระเบื้องและงานภายนอก', 'DRAFT', '2027-08-31', '10000000-0000-0000-0000-000000000006', '2026-10-05 09:00+07');
INSERT INTO project.baseline_tasks (baseline_id, task_id, seq, wbs_id, name, weight_pct, planned_start, planned_finish, is_critical)
SELECT '81000000-0000-0000-0000-000000000002', task_id, seq, wbs_id, name, weight_pct,
  planned_start + CASE WHEN seq >= 7 THEN 10 ELSE 0 END, planned_finish + CASE WHEN seq = 5 THEN 10 WHEN seq >= 7 THEN 10 ELSE 0 END, is_critical
FROM project.baseline_tasks WHERE baseline_id = '81000000-0000-0000-0000-000000000001';
INSERT INTO project.baseline_dependencies SELECT '81000000-0000-0000-0000-000000000002', predecessor_id, successor_id, kind, lag_days FROM project.baseline_dependencies;
UPDATE project.schedule_baselines SET status = 'SUPERSEDED' WHERE revision = 1;
UPDATE project.schedule_baselines SET status = 'ACTIVE', approved_at = '2026-10-07 14:00+07' WHERE revision = 2;

INSERT INTO project.daily_reports (id, doc_no, project_id, report_date, weather, manpower, obstacles, note, created_by, created_at)
SELECT ('82000000-0000-0000-0000-' || lpad(n::text, 12, '0'))::uuid, 'DR-2026-' || lpad(n::text, 5, '0'), '30000000-0000-0000-0000-000000000001', day, weather, crew, obstacles, note,
  ('10000000-0000-0000-0000-0000000000' || author)::uuid, day + time '17:30' AT TIME ZONE 'Asia/Bangkok'
FROM (VALUES
  (1, date '2026-06-05', 'แดดจัด',      24, NULL, 'เริ่มตอกเสาเข็มโซน A', '14'),
  (2, date '2026-09-05', 'ฝนตกหนัก',    18, 'ฝนตกหนักช่วงบ่าย หยุดเทคอนกรีต 3 ชั่วโมง', 'ปิดงานฐานราก', '14'),
  (3, date '2026-11-02', 'มีเมฆบางส่วน', 42, NULL, NULL, '20'),
  (4, date '2026-12-18', 'แดดจัด',      45, 'ปั๊มคอนกรีตเสีย 1 คัน', NULL, '14'),
  (5, date '2026-12-22', 'แดดจัด',      47, NULL, 'ถอดแบบชั้น 3 โซน B', '14')
) AS r(n, day, weather, crew, obstacles, note, author);
INSERT INTO project.progress_entries (report_id, task_id, previous_pct, new_pct)
SELECT ('82000000-0000-0000-0000-' || lpad(r::text, 12, '0'))::uuid, ('80000000-0000-0000-0000-' || lpad(t::text, 12, '0'))::uuid, was, now
FROM (VALUES (1, 1, 0, 10), (2, 1, 10, 100), (2, 2, 0, 30), (2, 3, 0, 5), (3, 2, 30, 100), (3, 3, 5, 55), (4, 3, 55, 80), (4, 4, 0, 25), (5, 3, 80, 90), (5, 4, 25, 35)) AS e(r, t, was, now);
UPDATE project.schedule_tasks t SET physical_pct = v.pct, actual_start = v.started, actual_finish = v.finished
FROM (VALUES (1, 100, date '2026-06-05', date '2026-09-05'), (2, 100, '2026-09-05', '2026-11-02'), (3, 80, '2026-09-05', NULL), (4, 25, '2026-12-18', NULL)) AS v(n, pct, started, finished)
WHERE t.id = ('80000000-0000-0000-0000-' || lpad(v.n::text, 12, '0'))::uuid;
UPDATE project.daily_reports SET status = 'APPROVED', approved_at = created_at + interval '2 hours' WHERE doc_no < 'DR-2026-00005';
INSERT INTO core.document_sequences (prefix, year, last_no) VALUES ('DR', 2026, 5);

-- อุปกรณ์หมุนเวียนในคลัง HQ พร้อมอัตราค่าเช่า 10 บาทต่อ ตร.ม. ต่อวัน ตามตัวอย่างใน SRS (100 ตร.ม. 15 วัน = 15,000 บาท)
INSERT INTO inventory.items (id, code, name, spec, unit, item_type, reference_price, status, created_by) VALUES
  ('40000000-0000-0000-0000-000000000004', 'FRM-001', 'แบบเหล็ก', 'แผ่น 60x120 ซม.', 'ตร.ม.', 'REUSABLE', 1000, 'ACTIVE', '10000000-0000-0000-0000-000000000013');
WITH b AS (
  INSERT INTO inventory.stock_balances (warehouse_id, item_id, on_hand, total_value) SELECT id, '40000000-0000-0000-0000-000000000004', 500, 500000 FROM inventory.warehouses WHERE kind = 'HQ' RETURNING *)
INSERT INTO inventory.stock_movements (warehouse_id, item_id, movement_type, qty, value, source_type, source_id, document_date, posting_date, created_by)
SELECT warehouse_id, item_id, 'OPENING', on_hand, total_value, 'OPENING_BALANCE', gen_random_uuid(), date '2026-06-01', date '2026-06-01', '10000000-0000-0000-0000-000000000011' FROM b;
INSERT INTO inventory.equipment_rental_rates (doc_no, item_id, depreciation, maintenance, rate_per_day, effective_from, status, approved_by, created_by) VALUES
  ('RR-2026-00001', '40000000-0000-0000-0000-000000000004', 7, 3, 10, '2026-06-01', 'APPROVED', '10000000-0000-0000-0000-000000000001', '10000000-0000-0000-0000-000000000010');

-- คนงานและเครื่องจักรจาก HR Feed อัตราค่าจ้างต้องเข้ารหัส จึงใส่ด้วย seed.Wages
INSERT INTO site.workers (id, employee_id, display_name, kind) VALUES
  ('90000000-0000-0000-0000-000000000001', 'W001', 'ช่างปูน สมมติ หนึ่ง', 'LABOR'),
  ('90000000-0000-0000-0000-000000000002', 'W002', 'กรรมกร สมมติ สอง', 'LABOR'),
  ('90000000-0000-0000-0000-000000000003', 'M001', 'รถขุด สมมติ PC200', 'MACHINE'),
  ('90000000-0000-0000-0000-000000000004', 'W003', 'ช่างเหล็ก สมมติ สาม', 'LABOR');
INSERT INTO project.project_members (project_id, user_id, role_code, added_by) VALUES
  ('30000000-0000-0000-0000-000000000001', '10000000-0000-0000-0000-000000000022', 'SAFETY_OFFICER', '10000000-0000-0000-0000-000000000006'),
  ('30000000-0000-0000-0000-000000000001', '10000000-0000-0000-0000-000000000023', 'SITE_ADMIN', '10000000-0000-0000-0000-000000000006');
INSERT INTO core.document_sequences (prefix, year, last_no) VALUES ('RR', 2026, 1);
COMMIT;
