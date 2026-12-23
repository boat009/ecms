import { useState } from 'react'
import { ErrorNote, Field } from './ui'

/** กล่องยืนยันคำสั่งที่ย้อนกลับไม่ได้และต้องมีเหตุผล */
export function ReasonForm({ title, detail, confirm, isPending, error, onConfirm, onClose }: {
  title: string
  detail: string
  confirm: string
  isPending: boolean
  error: unknown
  onConfirm: (reason: string) => void
  onClose: () => void
}) {
  const [reason, setReason] = useState('')
  return (
    <form className="card" onSubmit={(e) => { e.preventDefault(); onConfirm(reason) }}>
      <h2>{title}</h2>
      <p>{detail}</p>
      <ErrorNote error={error} withFields />
      <Field label="เหตุผล"><textarea rows={2} value={reason} onChange={(e) => setReason(e.target.value)} autoFocus /></Field>
      <div className="actions">
        <button type="submit" className="danger" disabled={isPending || !reason.trim()}>{confirm}</button>
        <button type="button" onClick={onClose}>ไม่ทำ</button>
      </div>
    </form>
  )
}
