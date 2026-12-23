/** บวกเลขทศนิยมแบบ string ด้วย BigInt ยอดรวมบนหน้าจอจึงตรงกับเซิร์ฟเวอร์ ช่องที่ยังกรอกไม่ครบนับเป็น 0 */
export function sum(values: string[], places: number): string {
  let total = 0n
  for (const v of values) {
    const [whole = '', fraction = ''] = v.split('.')
    if (/^\d+$/.test(whole) && /^\d*$/.test(fraction)) total += BigInt(whole + fraction.slice(0, places).padEnd(places, '0'))
  }
  const digits = total.toString().padStart(places + 1, '0')
  return `${digits.slice(0, -places)}.${digits.slice(-places)}`
}

/** ตัดตัวอักษรที่ไม่ใช่ตัวเลขออก รองรับการวางตัวเลขที่มีจุลภาค */
export const digitsOnly = (value: string) => value.replace(/\D/g, '')
export const decimalOnly = (value: string) => value.replace(/[^\d.]/g, '')

const scaled = (value: string): [digits: bigint, places: number] => {
  const [whole = '', fraction = ''] = value.split('.')
  return /^\d+$/.test(whole) && /^\d*$/.test(fraction) ? [BigInt(whole + fraction), fraction.length] : [0n, 0]
}

/** คูณเลขทศนิยมไม่ติดลบแบบ string ปัดครึ่งขึ้นเหมือนเซิร์ฟเวอร์ ค่าที่ยังกรอกไม่ครบนับเป็น 0 */
export function multiply(a: string, b: string, places: number): string {
  const [x, xPlaces] = scaled(a)
  const [y, yPlaces] = scaled(b)
  const product = x * y * 10n ** BigInt(places + 1)
  const rounded = (product / 10n ** BigInt(xPlaces + yPlaces) + 5n) / 10n
  const digits = rounded.toString().padStart(places + 1, '0')
  return `${digits.slice(0, -places)}.${digits.slice(-places)}`
}
