import { Link, useParams } from 'react-router'
import { api, unwrap } from '../../api/client'
import { Details, Table } from '../../components/Table'
import { ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht, formatDate } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { usePayment } from './payableData'

export function PaymentPage() {
  const { id = '' } = useParams()
  const { data: p, error } = usePayment(id)
  const params = { path: { id } }
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/ap-payments/{id}/submit', { params, body: { version } })))
  const cancel = useAction((version: number) => unwrap(api.POST('/api/v1/ap-payments/{id}/cancel', { params, body: { version } })))
  if (error) return <ErrorNote error={error} />
  if (!p) return <Loading />
  const busy = submit.isPending || cancel.isPending
  return (
    <>
      <PageHeader title={p.docNo} detail={<>{p.vendorName} <Status value={p.status} /></>}
        actions={p.canEdit && (
          <>
            <Link className="button" to="edit">แก้ไข</Link>
            <button type="button" className="danger" disabled={busy} onClick={() => cancel.mutate(p.version)}>ยกเลิกใบสั่งจ่าย</button>
            <button type="button" className="primary" disabled={busy} onClick={() => submit.mutate(p.version)}>ส่งอนุมัติ</button>
          </>
        )} />
      <ErrorNote error={submit.error ?? cancel.error} withFields />
      <div className="columns">
        <section className="card">
          <Details items={[
            ['จ่ายเข้าบัญชี', <>{p.bankCode} ลงท้าย {p.accountLast4}<div className="muted">{p.accountName}</div></>], ['วันที่จ่าย', formatDate(p.payOn)], ['ยอดจ่าย (บาท)', <b>{formatBaht(p.amount)}</b>],
            ['ผู้จัดทำ', p.createdBy], ['หมายเหตุ', p.note],
            ['ไฟล์ธนาคาร', p.exportId && <Link to={`/bank-exports/${p.exportId}`}>{p.exportNo}</Link>], ['ธนาคารโอนเมื่อ', p.paidOn && formatDate(p.paidOn)], ['เลขอ้างอิงของธนาคาร', p.bankReference],
          ]} />
          <Table rows={p.lines} rowKey={(l) => l.invoiceId}
            columns={[
              { head: 'ใบแจ้งหนี้', cell: (l) => <><Link to={`/payables/${l.invoiceId}`}>{l.invoiceNo}</Link> <Status value={l.status} /></> },
              { head: 'โครงการ', cell: (l) => l.projectCode ?? 'คลัง HQ' },
              { head: 'ครบกำหนด', cell: (l) => formatDate(l.dueDate) },
              { head: 'ยอดสุทธิ (บาท)', num: true, cell: (l) => formatBaht(l.payable) },
              { head: 'จ่ายครั้งนี้ (บาท)', num: true, cell: (l) => formatBaht(l.amount) },
            ]}
            foot={<tr><th colSpan={4}>รวม</th><td className="num">{formatBaht(p.amount)}</td></tr>} />
        </section>
        {p.route && <ApprovalPanel key={p.route.id} route={p.route} />}
      </div>
    </>
  )
}
