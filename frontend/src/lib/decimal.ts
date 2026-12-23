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
