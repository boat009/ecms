const DAY_MS = 86_400_000

/** เลขวันของวันที่แบบ YYYY-MM-DD ใช้หาระยะห่างโดยไม่ขึ้นกับเขตเวลา */
export const dayNumber = (date: string) => Math.floor(Date.parse(date) / DAY_MS)
export const dayToDate = (day: number) => new Date(day * DAY_MS).toISOString().slice(0, 10)

/** วันแรกของทุกเดือนที่อยู่ในช่วง รวมเดือนของวันเริ่ม */
export function monthStarts(from: number, to: number): number[] {
  const first = new Date(from * DAY_MS)
  const out: number[] = []
  for (let i = 0; ; i++) {
    const day = Date.UTC(first.getUTCFullYear(), first.getUTCMonth() + i, 1) / DAY_MS
    if (day > to) return out
    out.push(day)
  }
}
