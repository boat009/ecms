import { useState } from 'react'
import { Field, statusLabel, type StatusCode } from './ui'

/** ช่องค้นหาและกรองสถานะของหน้าทะเบียน ค้นทุกคำที่พิมพ์โดยไม่สนตัวพิมพ์ */
export function useFilter<T extends { status: StatusCode }>(rows: T[] | undefined, text: (row: T) => string) {
  const [query, setQuery] = useState('')
  const [status, setStatus] = useState('')
  const words = query.toLowerCase().split(/\s+/).filter(Boolean)
  const filtered = (rows ?? []).filter((r) => (!status || r.status === status) && words.every((w) => text(r).toLowerCase().includes(w)))
  return {
    rows: filtered,
    filters: !!rows?.length && (
      <div className="filters">
        <Field label="ค้นหา"><input type="search" value={query} onChange={(e) => setQuery(e.target.value)} /></Field>
        <Field label="สถานะ">
          <select value={status} onChange={(e) => setStatus(e.target.value)}>
            <option value="">ทุกสถานะ</option>
            {[...new Set(rows.map((r) => r.status))].map((s) => <option key={s} value={s}>{statusLabel(s)}</option>)}
          </select>
        </Field>
        <span className="muted count-text">{filtered.length} รายการ</span>
      </div>
    ),
  }
}
