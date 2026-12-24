import { expect, test } from 'vitest'
import { detailItems } from './labels'

test('รายละเอียดแสดงชื่อคน จำนวนเงิน และวันที่ให้คนอ่านได้', () => {
  const id = '10000000-0000-0000-0000-000000000006'
  expect(detailItems({ to: id, amount: '1234.5', report_date: '2026-12-22', clock_suspect: false, reason: '', extra_key: [1, 2] }, { [id]: 'กิตติ' })).toEqual([
    ['ไปยัง', 'กิตติ'], ['ยอด', '1,234.50 บาท'], ['วันที่รายงาน', '22 ธ.ค. 2569'], ['extra_key', '1, 2'],
  ])
})
