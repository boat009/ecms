import type { Schemas } from '../../api/client'

const LABELS: Record<Schemas['AccountingPeriodSummary']['status'], [string, string]> = { OPEN: ['เปิดอยู่', 'warn'], CLOSED: ['ปิดแล้ว', 'ok'], REOPENED: ['เปิดใหม่ชั่วคราว', 'bad'] }

export function PeriodStatus({ value }: { value: Schemas['AccountingPeriodSummary']['status'] }) {
  const [label, tone] = LABELS[value]
  return <span className={`tag ${tone}`}>{label}</span>
}
