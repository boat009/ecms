-- +goose Up
-- หลักฐานเวลาเครื่องชุดเดียวกับรายงานประจำวันและใบรับของ (00030, 00031)
ALTER TABLE site.safety_reports ADD COLUMN last_server_sync_at timestamptz;
COMMENT ON COLUMN site.safety_reports.last_server_sync_at IS 'เวลาเซิร์ฟเวอร์ตอนซิงค์ล่าสุดก่อนบันทึก บวก monotonic_elapsed_ms แล้วต้องตรงกับเวลาที่บันทึก';

-- +goose Down
ALTER TABLE site.safety_reports DROP COLUMN last_server_sync_at;
