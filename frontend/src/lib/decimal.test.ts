import { expect, test } from 'vitest'
import { decimalOnly, multiply, percent, subtract, sum } from './decimal'

test('รวมยอดโดยไม่เสียทศนิยม และข้ามช่องที่ยังกรอกไม่ครบ', () => {
  expect(sum(['0.1', '0.2', '9007199254740993', '', '.'], 2)).toBe('9007199254740993.30')
  expect(sum(['33.3333', '66.6667'], 4)).toBe('100.0000')
  expect(decimalOnly('1,250.50 บาท')).toBe('1250.50')
})

test('คูณจำนวนกับราคาโดยปัดครึ่งขึ้นเหมือนเซิร์ฟเวอร์', () => {
  expect(multiply('3', '33.335', 2)).toBe('100.01')
  expect(multiply('0.5', '0.01', 2)).toBe('0.01')
  expect(multiply('12345678901234.5', '1000', 2)).toBe('12345678901234500.00')
  expect(multiply('', '10', 2)).toBe('0.00')
})

test('หักยอดและคิดร้อยละเป็นสตางค์', () => {
  expect(subtract('100', '100.40', 2)).toBe('-0.40')
  expect(subtract('10', '-5.5', 2)).toBe('15.50')
  expect(sum(['-12.5', '2.5'], 2)).toBe('-10.00')
  expect(percent('50000.40', '7')).toBe('3500.03')
})
