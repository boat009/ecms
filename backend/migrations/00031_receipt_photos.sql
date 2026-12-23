-- +goose Up
-- +goose StatementBegin
-- ---------------------------------------------------------------- ใบรับของจากแอปมือถือ (NFR-1.2, 1.3)
ALTER TABLE procurement.goods_receipts
  ADD COLUMN device_captured_at    timestamptz,
  ADD COLUMN monotonic_elapsed_ms  bigint,
  ADD COLUMN last_server_offset_ms bigint,
  ADD COLUMN last_server_sync_at   timestamptz,
  ADD COLUMN clock_suspect         boolean NOT NULL DEFAULT false,
  ADD CONSTRAINT goods_receipts_capture CHECK (num_nulls(device_captured_at, monotonic_elapsed_ms, last_server_offset_ms, last_server_sync_at) IN (0, 4));
COMMENT ON COLUMN procurement.goods_receipts.device_captured_at IS 'เวลาจากเครื่องตอนตรวจรับ มีเฉพาะใบที่มาจากแอปมือถือ created_at คือเวลาที่ขึ้นระบบ';
COMMENT ON COLUMN procurement.goods_receipts.clock_suspect IS 'เวลาที่บันทึกอยู่ในอนาคต หรือไม่ตรงกับเวลาที่ผ่านไปจริงนับจากซิงค์ล่าสุด แสดงว่านาฬิกาเครื่องถูกปรับหรือเครื่องถูกเปิดใหม่';
-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
ALTER TABLE procurement.goods_receipts
  DROP COLUMN device_captured_at, DROP COLUMN monotonic_elapsed_ms, DROP COLUMN last_server_offset_ms, DROP COLUMN last_server_sync_at, DROP COLUMN clock_suspect;
-- +goose StatementEnd
