-- งานที่กำลังรออนุมัติ ให้ลองกดได้ทันทีหลังติดตั้ง แยกจาก dev.sql เพราะเทสต์ต้องเริ่มจากกล่องอนุมัติว่าง
BEGIN;
UPDATE project.daily_reports SET status = 'PENDING_L1_APPROVAL' WHERE doc_no = 'DR-2026-00005';
WITH q AS (
  INSERT INTO core.approval_requests (doc_type, doc_id, doc_no, round, title, project_id, amount, routed_amount, rule_id, created_by)
  SELECT 'DAILY_REPORT', '82000000-0000-0000-0000-000000000005', 'DR-2026-00005', 1, 'รายงานประจำวันที่ 2026-12-22', '30000000-0000-0000-0000-000000000001', 0, 0, id, '10000000-0000-0000-0000-000000000014'
  FROM core.toa_rules WHERE doc_type = 'DAILY_REPORT' RETURNING id)
INSERT INTO core.approval_slots (request_id, step_no, role_code, assigned_to, activated_at) SELECT id, 1, 'PM', '10000000-0000-0000-0000-000000000006', now() FROM q;
COMMIT;
