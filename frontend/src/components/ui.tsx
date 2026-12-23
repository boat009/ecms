import type { ReactNode } from 'react'
import { ApiError } from '../api/client'
import type { Schemas } from '../api/client'

export function PageHeader({ title, detail, actions }: { title: string; detail?: ReactNode; actions?: ReactNode }) {
  return (
    <header className="page-header">
      <div>
        <h1>{title}</h1>
        {detail && <p>{detail}</p>}
      </div>
      {actions && <div className="actions">{actions}</div>}
    </header>
  )
}

export function ErrorNote({ error }: { error: unknown }) {
  if (!error) return null
  return (
    <p className="note bad" role="alert">
      {error instanceof ApiError ? error.message : 'เกิดข้อผิดพลาดในหน้านี้ โปรดโหลดใหม่'}
    </p>
  )
}

export const Loading = () => <p className="muted" role="status">กำลังโหลด</p>

export const Empty = ({ children }: { children: ReactNode }) => <p className="empty">{children}</p>

const STATUS: Record<Schemas['RequisitionStatus'] | Schemas['ApprovalSlot']['status'], [label: string, tone: string]> = {
  DRAFT: ['ฉบับร่าง', ''],
  PENDING_APPROVAL: ['รออนุมัติ', 'warn'],
  RETURNED: ['ส่งกลับแก้ไข', 'warn'],
  REJECTED: ['ไม่อนุมัติ', 'bad'],
  APPROVED: ['อนุมัติแล้ว', 'ok'],
  ORDERED: ['ออก PO แล้ว', 'ok'],
  CANCELLED: ['ยกเลิก', ''],
  WAITING: ['รออนุมัติ', 'warn'],
}

export function Status({ value }: { value: keyof typeof STATUS }) {
  const [label, tone] = STATUS[value]
  return <span className={`tag ${tone}`}>{label}</span>
}

const TAGS: Record<string, string> = { OVER_BUDGET: 'เกินงบ', SPLIT_SUSPECTED: 'รวมยอดตามกฎ Anti-Splitting' }

export const Flags = ({ tags }: { tags: string[] }) => tags.map((t) => <span key={t} className="tag bad">{TAGS[t] ?? t}</span>)
