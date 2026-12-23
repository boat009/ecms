/** เปลี่ยนเลขงานก่อนหน้าหลังแทรกหรือลบบรรทัด next คืนเลขใหม่ หรือ null เมื่องานนั้นถูกลบ ข้อความที่ยังพิมพ์ไม่เสร็จคงไว้ตามเดิม */
export function renumber(predecessors: string, next: (no: number) => number | null): string {
  let removed = false
  const parts = predecessors.split(',').flatMap((part) => {
    const match = /^(\s*)(\d+)(.*)$/.exec(part)
    if (!match) return [part]
    const no = next(Number(match[2]))
    if (no === null) removed = true
    return no === null ? [] : [`${match[1]}${no}${match[3]}`]
  })
  return removed ? parts.join(',').trimStart() : parts.join(',')
}

const UNIT = 10_000 // น้ำหนักละเอียด 4 ตำแหน่ง

/** ปรับน้ำหนักทุกงานตามสัดส่วนเดิมให้รวมได้ 100 พอดี เศษจากการปัดรวมไว้ที่งานที่หนักที่สุด */
export function scaleWeights(weights: string[]): string[] {
  const units = weights.map((w) => Math.round((Number(w) || 0) * UNIT))
  const total = units.reduce((a, b) => a + b, 0)
  if (total === 0) return weights
  const scaled = units.map((u) => Math.round((u * 100 * UNIT) / total))
  const heaviest = scaled.indexOf(Math.max(...scaled))
  scaled[heaviest] = (scaled[heaviest] ?? 0) + 100 * UNIT - scaled.reduce((a, b) => a + b, 0)
  return scaled.map((u) => String(u / UNIT))
}
