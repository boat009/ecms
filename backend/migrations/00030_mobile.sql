-- +goose Up
-- +goose StatementBegin
-- ---------------------------------------------------------------- เข้าสู่ระบบบนมือถือ (NFR-2.1, 2.2)
CREATE TABLE iam.mobile_login_codes (
  code_hash  bytea PRIMARY KEY,
  challenge  text NOT NULL,
  user_id    uuid NOT NULL REFERENCES iam.users(id),
  mfa        boolean NOT NULL,
  expires_at timestamptz NOT NULL
);
COMMENT ON TABLE iam.mobile_login_codes IS 'รหัสใช้ครั้งเดียวที่แอปนำมาแลกเป็น session หลังผ่าน SSO ผูกกับ PKCE ของแอปเครื่องนั้น';
GRANT SELECT, INSERT, DELETE ON iam.mobile_login_codes TO ecms_app;

UPDATE iam.sessions SET client = 'WEB', revoked_at = coalesce(revoked_at, now()) WHERE client = 'MOBILE';
ALTER TABLE iam.sessions
  ADD COLUMN unlock_hash bytea,
  ADD CONSTRAINT sessions_unlock_mobile CHECK ((client = 'MOBILE') = (unlock_hash IS NOT NULL));
COMMENT ON COLUMN iam.sessions.unlock_hash IS 'กุญแจที่แอปใช้ปลุก session หลังไม่ใช้งานเกิน 30 นาที แอปอ่านได้เมื่อผู้ใช้ผ่าน biometric';

-- ---------------------------------------------------------------- จับการปรับนาฬิกาเครื่องขณะออฟไลน์ (NFR-1.2, TC-MOB-031)
ALTER TABLE core.attachments ADD COLUMN last_server_sync_at timestamptz;
ALTER TABLE project.daily_reports ADD COLUMN last_server_sync_at timestamptz;
COMMENT ON COLUMN project.daily_reports.last_server_sync_at IS 'เวลาเซิร์ฟเวอร์ตอนซิงค์ล่าสุดก่อนบันทึก บวก monotonic_elapsed_ms แล้วต้องตรงกับเวลาที่บันทึก';
COMMENT ON COLUMN project.daily_reports.clock_suspect IS 'เวลาที่บันทึกอยู่ในอนาคต หรือไม่ตรงกับเวลาที่ผ่านไปจริงนับจากซิงค์ล่าสุด แสดงว่านาฬิกาเครื่องถูกปรับหรือเครื่องถูกเปิดใหม่';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE project.daily_reports DROP COLUMN last_server_sync_at;
ALTER TABLE core.attachments DROP COLUMN last_server_sync_at;
COMMENT ON COLUMN project.daily_reports.clock_suspect IS 'เวลาที่บันทึกอยู่ในอนาคตเมื่อเทียบกับเซิร์ฟเวอร์ แสดงว่านาฬิกาเครื่องถูกปรับ';
ALTER TABLE iam.sessions DROP COLUMN unlock_hash;
DROP TABLE iam.mobile_login_codes;
-- +goose StatementEnd
