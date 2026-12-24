/** แปลงเลขจำนวนเต็มที่คูณ 10^places ไว้กลับเป็นข้อความ */
function unscale(value: bigint, places: number): string {
  const digits = (value < 0n ? -value : value).toString().padStart(places + 1, '0')
  return `${value < 0n ? '-' : ''}${digits.slice(0, -places)}.${digits.slice(-places)}`
}

/** บวกเลขทศนิยมแบบ string ด้วย BigInt ยอดรวมบนหน้าจอจึงตรงกับเซิร์ฟเวอร์ ช่องที่ยังกรอกไม่ครบนับเป็น 0 */
export function sum(values: string[], places: number): string {
  let total = 0n
  for (const v of values) {
    const negative = v.startsWith('-')
    const [whole = '', fraction = ''] = (negative ? v.slice(1) : v).split('.')
    if (/^\d+$/.test(whole) && /^\d*$/.test(fraction)) total += BigInt(whole + fraction.slice(0, places).padEnd(places, '0')) * (negative ? -1n : 1n)
  }
  return unscale(total, places)
}

export const subtract = (a: string, b: string, places: number) => sum([a, b.startsWith('-') ? b.slice(1) : `-${b}`], places)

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
  return unscale(rounded, places)
}

/** ร้อยละของยอดเงิน เช่น VAT ปัดเป็นสตางค์ */
export const percent = (value: string, rate: string) => multiply(multiply(value, rate, 6), '0.01', 2)
