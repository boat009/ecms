import { expect, test } from 'vitest'
import { decimalOnly, sum } from './decimal'

test('รวมยอดโดยไม่เสียทศนิยม และข้ามช่องที่ยังกรอกไม่ครบ', () => {
  expect(sum(['0.1', '0.2', '9007199254740993', '', '.'], 2)).toBe('9007199254740993.30')
  expect(sum(['33.3333', '66.6667'], 4)).toBe('100.0000')
  expect(decimalOnly('1,250.50 บาท')).toBe('1250.50')
})
