import { Link, useParams } from 'react-router'
import { api, unwrap } from '../../api/client'
import { Details, ItemCell, Table } from '../../components/Table'
import { ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht, formatDate, formatQty } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { useTimesheet, WORKER_KINDS } from './timesheetData'

export function TimesheetPage() {
  const { id = '' } = useParams()
  const { data: t, error } = useTimesheet(id)
  const params = { path: { id } }
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/timesheets/{id}/submit', { params, body: { version } })))
  const cancel = useAction((version: number) => unwrap(api.POST('/api/v1/timesheets/{id}/cancel', { params, body: { version } })))
  if (error) return <ErrorNote error={error} />
  if (!t) return <Loading />
  const busy = submit.isPending || cancel.isPending
  return (
    <>
      <PageHeader title={t.docNo} detail={<>ลงเวลาวันที่ {formatDate(t.workDate)} <Status value={t.status} /></>}
        actions={t.canEdit && (
          <>
            <Link className="button" to="edit">แก้ไข</Link>
            <button type="button" className="danger" disabled={busy} onClick={() => cancel.mutate(t.version)}>ยกเลิกใบนี้</button>
            <button type="button" className="primary" disabled={busy} onClick={() => submit.mutate(t.version)}>ส่งอนุมัติ</button>
          </>
        )} />
      <ErrorNote error={submit.error ?? cancel.error} withFields />
      <div className="columns">
        <section className="card">
          <Details items={[['โครงการ', `${t.projectCode} ${t.projectName}`], ['ผู้ลงเวลา', t.createdBy], ['ต้นทุนรวม', t.cost && `${formatBaht(t.cost)} บาท`], ['หมายเหตุ', t.note]]} />
          <Table rows={t.lines} rowKey={(l) => l.workerId + l.wbsId}
            columns={[
              { head: 'ชื่อ', cell: (l) => <ItemCell name={l.workerName} code={l.employeeId} note={WORKER_KINDS[l.kind]} /> },
              { head: 'WBS', cell: (l) => `${l.wbsCode} ${l.wbsName}` },
              { head: 'ชั่วโมง', num: true, cell: (l) => formatQty(l.hours) },
            ]}
            foot={<tr><th colSpan={2}>รวม</th><td className="num">{formatQty(t.hours)}</td></tr>} />
        </section>
        {t.route && <ApprovalPanel key={t.route.id} route={t.route} />}
      </div>
    </>
  )
}
