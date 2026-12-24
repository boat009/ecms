import { useState } from 'react'

/** บรรทัดในฟอร์มที่เพิ่ม แก้ และลบได้ เริ่มด้วยบรรทัดว่างหนึ่งบรรทัดเมื่อยังไม่มีข้อมูล */
export function useLines<T extends object>(blank: T, existing: T[] = []) {
  const keyed = (line: T) => ({ ...line, key: crypto.randomUUID() as string })
  const [lines, setLines] = useState(() => (existing.length ? existing : [blank]).map(keyed))
  return {
    lines,
    add: () => setLines([...lines, keyed(blank)]),
    remove: (key: string) => setLines(lines.filter((l) => l.key !== key)),
    change: (key: string, change: Partial<T>) => setLines(lines.map((l) => (l.key === key ? { ...l, ...change } : l))),
    reset: () => setLines([keyed(blank)]),
  }
}
