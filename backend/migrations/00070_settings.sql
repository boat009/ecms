-- +goose Up
-- +goose StatementBegin

-- ---------------------------------------------------------------- ผู้ใช้
ALTER TABLE iam.users ADD COLUMN version integer NOT NULL DEFAULT 1;

-- ---------------------------------------------------------------- พารามิเตอร์ (SRS 4.1 หมายเหตุ 9)
ALTER TABLE core.parameter_changes
  ADD COLUMN doc_no text NOT NULL UNIQUE,
  DROP CONSTRAINT parameter_changes_status_check,
  ADD CONSTRAINT parameter_changes_status_check CHECK (status IN ('PENDING_APPROVAL','APPROVED','REJECTED','RETURNED'));
CREATE UNIQUE INDEX parameter_changes_one_open ON core.parameter_changes (parameter_key) WHERE status = 'PENDING_APPROVAL';
INSERT INTO core.system_control_parameters (key, value, description) VALUES
  ('anti_split_po_match', '"PROJECT_VENDOR"', 'SRS 6.2 ข้อ 3: PO รวมยอดด้วย PROJECT_VENDOR หรือ VENDOR');

-- ---------------------------------------------------------------- ตาราง TOA แบบมีเวอร์ชัน
ALTER TABLE core.toa_versions
  ADD COLUMN doc_id uuid NOT NULL DEFAULT gen_random_uuid() UNIQUE,
  ADD COLUMN doc_no text UNIQUE,
  ADD COLUMN base_id integer REFERENCES core.toa_versions(id),
  ADD COLUMN reason text NOT NULL DEFAULT '',
  ADD COLUMN created_by uuid REFERENCES iam.users(id),
  ADD COLUMN version integer NOT NULL DEFAULT 1,
  ALTER COLUMN effective_from DROP NOT NULL,
  DROP CONSTRAINT toa_versions_status_check,
  ADD CONSTRAINT toa_versions_status_check CHECK (status IN ('DRAFT','PENDING_APPROVAL','RETURNED','REJECTED','CANCELLED','ACTIVE','RETIRED')),
  ADD CONSTRAINT toa_versions_effective CHECK ((effective_from IS NOT NULL) = (status IN ('ACTIVE','RETIRED')));
UPDATE core.toa_versions SET doc_no = 'TOA-2026-00001', created_by = '00000000-0000-0000-0000-000000000001';
INSERT INTO core.document_sequences (prefix, year, last_no) VALUES ('TOA', 2026, 1);
ALTER TABLE core.toa_versions ALTER COLUMN doc_no SET NOT NULL, ALTER COLUMN created_by SET NOT NULL;
CREATE UNIQUE INDEX toa_versions_one_open ON core.toa_versions ((true)) WHERE status IN ('DRAFT','PENDING_APPROVAL','RETURNED');
COMMENT ON COLUMN core.toa_versions.base_id IS 'เวอร์ชันที่ใช้อยู่ตอนเริ่มร่าง ใช้แสดงส่วนที่เปลี่ยนให้ผู้อนุมัติเห็น';
COMMENT ON COLUMN core.toa_versions.effective_from IS 'วันที่ MD อนุมัติ เอกสารที่ส่งไปก่อนหน้ายังใช้เส้นทางเดิม';

-- ---------------------------------------------------------------- สิทธิ์มอบอำนาจ เฉพาะบทบาทที่อนุมัติเอกสารได้
INSERT INTO iam.role_permissions (role_code, resource, action)
SELECT code, 'delegation', unnest(ARRAY['CREATE','READ']) FROM iam.roles WHERE tier IN ('L1','L2','L3','L4')
UNION ALL SELECT 'INTERNAL_AUDIT', 'delegation', 'READ'
UNION ALL SELECT 'SYSTEM_ADMIN', 'delegation', unnest(ARRAY['READ','UPDATE']);
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DELETE FROM iam.role_permissions WHERE resource = 'delegation';
COMMENT ON COLUMN core.toa_versions.effective_from IS NULL;
DROP INDEX core.toa_versions_one_open;
DELETE FROM core.document_sequences WHERE prefix = 'TOA';
ALTER TABLE core.toa_versions
  DROP CONSTRAINT toa_versions_effective,
  DROP CONSTRAINT toa_versions_status_check,
  ADD CONSTRAINT toa_versions_status_check CHECK (status IN ('DRAFT','ACTIVE','RETIRED')),
  ALTER COLUMN effective_from SET NOT NULL,
  DROP COLUMN doc_id, DROP COLUMN doc_no, DROP COLUMN base_id, DROP COLUMN reason, DROP COLUMN created_by, DROP COLUMN version;
DELETE FROM core.system_control_parameters WHERE key = 'anti_split_po_match';
DROP INDEX core.parameter_changes_one_open;
ALTER TABLE core.parameter_changes
  DROP COLUMN doc_no,
  DROP CONSTRAINT parameter_changes_status_check,
  ADD CONSTRAINT parameter_changes_status_check CHECK (status IN ('PENDING_APPROVAL','APPROVED','REJECTED'));
ALTER TABLE iam.users DROP COLUMN version;
-- +goose StatementEnd
