import { Link, useParams } from 'react-router'
import { api, unwrap } from '../../api/client'
import { Details, Table } from '../../components/Table'
import { ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { subtract, sum } from '../../lib/decimal'
import { formatBaht } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { useBudgetTransfer } from './useBudgetTransfer'

export function BudgetTransferPage() {
  const { id = '' } = useParams()
  const { data: t, error } = useBudgetTransfer(id)
  const params = { path: { id } }
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/budget-transfers/{id}/submit', { params, body: { version } })))
  const cancel = useAction((version: number) => unwrap(api.POST('/api/v1/budget-transfers/{id}/cancel', { params, body: { version } })))
  if (error) return <ErrorNote error={error} />
  if (!t) return <Loading />
  const busy = submit.isPending || cancel.isPending
  const done = ['APPROVED', 'REJECTED', 'CANCELLED'].includes(t.status)
  const after = (value: string | null, change: (v: string) => string) => (value === null ? '-' : formatBaht(change(value)))
  return (
    <>
      <PageHeader title={t.docNo} detail={<Status value={t.status} />}
        actions={t.canEdit && (
          <>
            <Link className="button" to="edit">แก้ไข</Link>
            <button type="button" className="danger" disabled={busy} onClick={() => cancel.mutate(t.version)}>ยกเลิกใบโอน</button>
            <button type="button" className="primary" disabled={busy} onClick={() => submit.mutate(t.version)}>ส่งอนุมัติ</button>
          </>
        )} />
      <ErrorNote error={submit.error ?? cancel.error} withFields />
      <div className="columns">
        <section className="card">
          <Details items={[['จำนวนเงินที่โอน (บาท)', <b>{formatBaht(t.amount)}</b>], ['เหตุผล', t.reason], ['ผู้จัดทำ', t.createdBy]]} />
          <Table rows={[{ label: 'จาก', side: t.from, left: t.fromRemaining, change: (v: string) => subtract(v, t.amount, 2) }, { label: 'ไป', side: t.to, left: t.toRemaining, change: (v: string) => sum([v, t.amount], 2) }]} rowKey={(r) => r.label}
            columns={[
              { head: '', cell: (r) => <b>{r.label}</b> },
              { head: 'โครงการและ WBS', cell: (r) => <>{r.side.projectCode}<div className="muted">{r.side.wbsCode} {r.side.wbsName}</div></> },
              { head: 'งบคงเหลือปัจจุบัน (บาท)', num: true, cell: (r) => (r.left === null ? '-' : formatBaht(r.left)) },
              !done && { head: 'หลังโอน (บาท)', num: true, cell: (r) => after(r.left, r.change) },
            ]} />
        </section>
        {t.route && <ApprovalPanel key={t.route.id} route={t.route} />}
      </div>
    </>
  )
}
