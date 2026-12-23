import { useState, type ReactNode } from 'react'
import type { Schemas } from '../api/client'
import { decimalOnly } from '../lib/decimal'
import { Field } from './ui'

interface DraftLine {
  key: string
  itemId: string
  qty: string
}

export interface ItemOption {
  id: string
  unit: string
  label: string
}

const newLine = (itemId = '', qty = ''): DraftLine => ({ key: crypto.randomUUID(), itemId, qty })

export const isQty = (value: string) => /^\d+(\.\d{1,4})?$/.test(value) && Number(value) > 0

/** สถานะของรายการสินค้าและจำนวนในฟอร์ม */
export function useItemLines(existing?: Schemas['QtyLine'][]) {
  const [lines, setLines] = useState<DraftLine[]>(() => (existing?.length ? existing.map((l) => newLine(l.itemId, l.qty)) : [newLine()]))
  return { lines, setLines, value: lines.map(({ itemId, qty }) => ({ itemId, qty })), complete: lines.every((l) => l.itemId && isQty(l.qty)) }
}

export function ItemLines({ state, options, fields, note, legend = 'รายการวัสดุ' }: {
  state: ReturnType<typeof useItemLines>
  options: ItemOption[]
  fields: Record<string, string>
  note?: (itemId: string, qty: string) => ReactNode
  legend?: string
}) {
  const { lines, setLines } = state
  const setLine = (key: string, change: Partial<DraftLine>) => setLines(lines.map((l) => (l.key === key ? { ...l, ...change } : l)))
  return (
    <fieldset>
      <legend>{legend}</legend>
      {lines.map((line, i) => {
        const item = options.find((x) => x.id === line.itemId)
        const others = new Set(lines.filter((l) => l.key !== line.key).map((l) => l.itemId))
        return (
          <div className="line" key={line.key}>
            <Field label={`วัสดุ บรรทัดที่ ${i + 1}`} error={fields[`lines.${i}.itemId`]}>
              <select value={line.itemId} onChange={(e) => setLine(line.key, { itemId: e.target.value })} required>
                <option value="">เลือกวัสดุ</option>
                {options.filter((x) => !others.has(x.id)).map((x) => <option key={x.id} value={x.id}>{x.label}</option>)}
              </select>
            </Field>
            <Field label={item ? `จำนวน (${item.unit})` : 'จำนวน'} error={fields[`lines.${i}.qty`]}>
              <input inputMode="decimal" value={line.qty} onChange={(e) => setLine(line.key, { qty: decimalOnly(e.target.value) })} required />
            </Field>
            <button type="button" onClick={() => setLines(lines.filter((l) => l.key !== line.key))} disabled={lines.length === 1} aria-label={`ลบบรรทัดที่ ${i + 1}`}>ลบ</button>
            {item && note?.(item.id, line.qty)}
          </div>
        )
      })}
      <button type="button" onClick={() => setLines([...lines, newLine()])}>เพิ่มรายการ</button>
    </fieldset>
  )
}
