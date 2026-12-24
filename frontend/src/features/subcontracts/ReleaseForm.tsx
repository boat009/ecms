import { useState } from 'react'
import type { Schemas } from '../../api/client'
import { ErrorNote, Field } from '../../components/ui'
import { decimalOnly } from '../../lib/decimal'
import { formatBaht } from '../../lib/format'

export function ReleaseForm({ available, initial, form, onClose }: {
  /** ยอดที่คืนได้ ไม่ระบุเมื่อแก้ใบเดิม เพราะยอดของใบนั้นถูกกันไว้แล้ว */
  available?: string
  initial?: { amount: string; note: string }
  form: { save: (body: Schemas['RetentionReleaseInput']) => void; isPending: boolean; error: unknown; fields: Record<string, string> }
  onClose: () => void
}) {
  const [amount, setAmount] = useState(initial?.amount ?? available ?? '')
  const [note, setNote] = useState(initial?.note ?? '')
  return (
    <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); form.save({ amount, note }) }}>
      <h2>คืนเงินประกันผลงาน</h2>
      <ErrorNote error={form.error} />
      <div className="grid">
        <Field label="จำนวนที่คืน (บาท)" error={form.fields.amount} {...(available && { hint: `คืนได้ไม่เกิน ${formatBaht(available)} บาท` })}>
          <input inputMode="decimal" value={amount} onChange={(e) => setAmount(decimalOnly(e.target.value))} required />
        </Field>
        <Field label="หมายเหตุ" error={form.fields.note}><input value={note} onChange={(e) => setNote(e.target.value)} /></Field>
      </div>
      <div className="actions">
        <button type="submit" className="primary" disabled={form.isPending || !(Number(amount) > 0)}>บันทึกฉบับร่าง</button>
        <button type="button" onClick={onClose}>ยกเลิก</button>
      </div>
    </form>
  )
}
