import type { Schemas } from '../../api/client'

const STATES: Record<Schemas['GLBatchSummary']['status'], [string, string]> = { READY: ['รอเข้า ERP', 'warn'], POSTED: ['เข้า ERP แล้ว', 'ok'], FAILED: ['หยุดส่ง ต้องแก้ไข', 'bad'] }

export function BatchStatus({ batch: b }: { batch: Schemas['GLBatchSummary'] }) {
  const [label, tone] = STATES[b.status]
  return <span className={`tag ${tone}`}>{label}</span>
}

/** ยอดควบคุมใน ERP ตรงกับ ECMS หรือไม่ */
export function ControlTotal({ batch: b }: { batch: Schemas['GLBatchSummary'] }) {
  if (b.erpDebit === null || b.erpCredit === null) return <span className="muted">รอผล</span>
  const same = Number(b.erpDebit) === Number(b.debit) && Number(b.erpCredit) === Number(b.credit)
  return <span className={`tag ${same ? 'ok' : 'bad'}`}>{same ? 'ยอดตรง' : 'ยอดไม่ตรง'}</span>
}
