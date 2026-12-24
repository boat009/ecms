import { useState } from 'react'

const PAGE_SIZE = 50

/** แบ่งหน้าตารางยาว เช่น BOQ หลายพันบรรทัด */
export function usePaged<T>(rows: T[]) {
  const [wanted, setPage] = useState(0)
  const last = Math.max(0, Math.ceil(rows.length / PAGE_SIZE) - 1)
  const page = Math.min(wanted, last)
  const offset = page * PAGE_SIZE
  return {
    offset,
    visible: rows.slice(offset, offset + PAGE_SIZE),
    showRow: (index: number) => setPage(Math.floor(index / PAGE_SIZE)),
    pager: last > 0 && (
      <div className="pager">
        <button type="button" disabled={page === 0} onClick={() => setPage(page - 1)}>ก่อนหน้า</button>
        <span>บรรทัด {offset + 1} ถึง {Math.min(offset + PAGE_SIZE, rows.length)} จาก {rows.length}</span>
        <button type="button" disabled={page === last} onClick={() => setPage(page + 1)}>ถัดไป</button>
      </div>
    ),
  }
}
