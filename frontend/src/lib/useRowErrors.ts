import { useState } from 'react'
import { ApiError } from '../api/client'

/** ข้อผิดพลาดรายบรรทัดจาก API เช่น lines.0.qty เมื่อบันทึกไม่ผ่านจะเปิดหน้าที่มีบรรทัดผิดบรรทัดแรกให้หนึ่งครั้ง */
export function useRowErrors(error: Error | null, group: string, showRow: (index: number) => void): Map<number, string[]> {
  const rows = new Map<number, string[]>()
  for (const [field, message] of Object.entries(error instanceof ApiError ? error.fields : {})) {
    const [name, index] = field.split('.')
    if (name === group && index) rows.set(Number(index), [...(rows.get(Number(index)) ?? []), message])
  }
  const [shown, setShown] = useState(error)
  if (shown !== error) {
    setShown(error)
    if (rows.size > 0) showRow(Math.min(...rows.keys()))
  }
  return rows
}
