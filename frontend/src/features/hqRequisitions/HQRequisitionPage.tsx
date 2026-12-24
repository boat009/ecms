import { Link, useParams } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Details, ItemCell, Table } from '../../components/Table'
import { ErrorNote, Flags, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht, formatDate, formatPrice, formatQty } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { useHQRequisition } from './hqRequisitionData'

export function HQRequisitionPage() {
  const { id = '' } = useParams()
  const me = useMe()
  const { data: r, error } = useHQRequisition(id)
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/hq-requisitions/{id}/submit', { params: { path: { id } }, body: { version } })))
  if (error) return <ErrorNote error={error} />
  if (!r) return <Loading />
  return (
    <>
      <PageHeader title={r.docNo} detail={<><Status value={r.status} /> <Flags tags={r.route?.tags ?? []} /></>}
        actions={
          <>
            {r.canEdit && <Link className="button" to="edit">แก้ไข</Link>}
            {r.canEdit && <button type="button" className="primary" disabled={submit.isPending} onClick={() => submit.mutate(r.version)}>ส่งอนุมัติ</button>}
            {r.status === 'APPROVED' && can(me, 'po', 'CREATE') && <Link className="button primary" to={`/purchase-orders/new?pr=${r.id}`}>ออกใบสั่งซื้อ</Link>}
          </>
        } />
      <ErrorNote error={submit.error} withFields />
      {r.canEdit && r.bySystem && <p className="note warn">ใบนี้ระบบร่างให้ ถ้าแก้ไข คุณจะเป็นผู้ขอและตรวจรับของใบนี้เองไม่ได้ ถ้าส่งโดยไม่แก้ คุณยังตรวจรับได้</p>}
      <div className="columns">
        <section className="card">
          <Details items={[['วัตถุประสงค์', r.purpose], ['งบคลังกลาง', `ปี ${r.budgetYear + 543}`], ['ต้องการใช้', formatDate(r.neededBy)], ['ผู้ขอ', r.bySystem ? 'ระบบ (ถึงจุดสั่งซื้อ)' : r.createdBy]]} />
          <Table rows={r.lines} rowKey={(l) => l.itemId}
            columns={[
              { head: 'รายการ', cell: (l) => <ItemCell name={l.itemName} code={l.itemCode} /> },
              { head: 'จำนวน', num: true, cell: (l) => `${formatQty(l.qty)} ${l.unit}` },
              !me.hidesCost && { head: 'ราคาต่อหน่วย', num: true, cell: (l) => l.unitPrice && formatPrice(l.unitPrice) },
              !me.hidesCost && { head: 'รวม (บาท)', num: true, cell: (l) => l.amount && formatBaht(l.amount) },
            ]}
            foot={r.total && <tr><th colSpan={3}>รวม ไม่รวม VAT</th><td className="num">{formatBaht(r.total)}</td></tr>} />
        </section>
        {r.route && <ApprovalPanel key={r.route.id} route={r.route} />}
      </div>
    </>
  )
}
