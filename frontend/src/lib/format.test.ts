import { expect, test } from 'vitest'
import { formatBaht, formatQty } from './format'

test('แสดงยอดเงินขนาดใหญ่โดยไม่เสียทศนิยม', () => {
  expect(formatBaht('9007199254740993.25')).toBe('9,007,199,254,740,993.25')
  expect(formatBaht('-500')).toBe('-500.00')
  expect(formatQty('12.5000')).toBe('12.5')
})
