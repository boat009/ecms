import { expect, test } from 'vitest'
import { sum } from '../../lib/decimal'
import { renumber, scaleWeights } from './planEdit'

test('ลบงานที่ 3 แล้วเลขงานก่อนหน้าเลื่อนตาม และเอางานที่ถูกลบออก', () => {
  const next = (no: number) => (no === 3 ? null : no > 3 ? no - 1 : no)
  expect(renumber('2, 3FS+2, 5SS-1', next)).toBe('2, 4SS-1')
  expect(renumber('3, 4', next)).toBe('3')
  expect(renumber('3', next)).toBe('')
  expect(renumber('2, ', next)).toBe('2, ')
})

test('ปรับน้ำหนักให้รวม 100 พอดีแม้มีเศษจากการปัด', () => {
  const scaled = scaleWeights(['1', '1', '1'])
  expect(scaled).toEqual(['33.3334', '33.3333', '33.3333'])
  expect(sum(scaled, 4)).toBe('100.0000')
  expect(scaleWeights(['', '0'])).toEqual(['', '0'])
})
