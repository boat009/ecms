import { useState } from 'react'
import { decimalOnly } from '../lib/decimal'
import { formatQty, todayInBangkok } from '../lib/format'
import { isQty } from './ItemLines'
import { ErrorNote, Field } from './ui'

/** QC ประเมินสภาพของก่อนคืนคลัง HQ ใช้ทั้งวัสดุและอุปกรณ์หมุนเวียน */
export function ConditionForm({ title, isPending, error, onInspect }: { title: string; isPending: boolean; error: unknown; onInspect: (passed: boolean, note: string) => void }) {
  const [note, setNote] = useState('')
  return (
    <div className="card form">
      <h2>{title}</h2>
      <ErrorNote error={error} withFields />
      <Field label="บันทึกผลตรวจ (จำเป็นเมื่อไม่ผ่าน)"><textarea rows={2} value={note} onChange={(e) => setNote(e.target.value)} /></Field>
      <div className="actions">
        <button type="button" className="primary" disabled={isPending} onClick={() => onInspect(true, note)}>ผ่าน</button>
        <button type="button" className="danger" disabled={isPending || !note.trim()} onClick={() => onInspect(false, note)}>ไม่ผ่าน</button>
      </div>
    </div>
  )
}

export function ReceiveForm({ lines, substitute, shortNote, isPending, error, onReceive }: {
  lines: { id: string; itemName: string; unit: string; qty: string }[]
  /** ผู้ใช้ทำแทนผู้รับของประจำ ต้องระบุเหตุผล */
  substitute: boolean
  shortNote: string
  isPending: boolean
  error: unknown
  onReceive: (input: { documentDate: string; substituteReason: string; lines: { id: string; qty: string }[] }) => void
}) {
  const [documentDate, setDocumentDate] = useState(todayInBangkok())
  const [substituteReason, setSubstituteReason] = useState('')
  const [qty, setQty] = useState<Record<string, string>>({})
  const counted = (id: string) => qty[id] ?? ''
  const short = lines.some((l) => counted(l.id) !== '' && Number(counted(l.id)) < Number(l.qty))
  const ready = lines.every((l) => isQty(counted(l.id)) || Number(counted(l.id) || 'x') === 0) && (!substitute || substituteReason.trim())
  return (
    <form className="card form" noValidate onSubmit={(e) => {
      e.preventDefault()
      onReceive({ documentDate, substituteReason, lines: lines.map((l) => ({ id: l.id, qty: counted(l.id) })) })
    }}>
      <h2>ตรวจรับของที่ปลายทาง</h2>
      <ErrorNote error={error} withFields />
      <div className="grid">
        <Field label="วันที่รับ"><input type="date" max={todayInBangkok()} value={documentDate} onChange={(e) => setDocumentDate(e.target.value)} required /></Field>
        {lines.map((l) => (
          <Field key={l.id} label={`${l.itemName} นับได้ (${l.unit}) จากที่ส่ง ${formatQty(l.qty)}`}>
            <input inputMode="decimal" value={counted(l.id)} onChange={(e) => setQty({ ...qty, [l.id]: decimalOnly(e.target.value) })} />
          </Field>
        ))}
        {substitute && <Field label="เหตุผลที่ทำแทนผู้รับของประจำ"><input value={substituteReason} onChange={(e) => setSubstituteReason(e.target.value)} required /></Field>}
      </div>
      {short && <p className="note warn">{shortNote}</p>}
      <div className="actions"><button type="submit" className="primary" disabled={isPending || !ready}>บันทึกรับของ</button></div>
    </form>
  )
}
