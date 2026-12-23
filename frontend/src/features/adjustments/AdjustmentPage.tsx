import { Link, useParams } from 'react-router'
import { api, unwrap } from '../../api/client'
import { Details } from '../../components/Table'
import { ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht, formatDate, formatQty } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { ADJUSTMENT_KINDS, useAdjustment } from './adjustmentData'

export function AdjustmentPage() {
  const { id = '' } = useParams()
  const { data: a, error } = useAdjustment(id)
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/stock-adjustments/{id}/submit', { params: { path: { id } }, body: { version } })))
  if (error) return <ErrorNote error={error} />
  if (!a) return <Loading />
  return (
    <>
      <PageHeader title={a.docNo} detail={<>{ADJUSTMENT_KINDS[a.kind]} <Status value={a.status} /></>}
        actions={a.canEdit && (
          <>
            <Link className="button" to="edit">แก้ไข</Link>
            <button type="button" className="primary" disabled={submit.isPending} onClick={() => submit.mutate(a.version)}>ส่งอนุมัติ</button>
          </>
        )} />
      <ErrorNote error={submit.error} withFields />
      <div className="columns">
        <section className="card">
          <Details items={[
            ['สินค้า', `${a.itemCode} ${a.itemName}`], ['คลัง', a.warehouseName], ['WBS', a.wbsCode],
            ['จำนวน', Number(a.qty) > 0 && `${formatQty(a.qty)} ${a.unit}`], ['มูลค่า', a.amount && `${formatBaht(a.amount)} บาท`],
            ['ใบตรวจนับ', a.countId && <Link to={`/stock-counts/${a.countId}`}>{a.countDocNo}</Link>], ['ใบโอนที่ของขาด', a.transferDocNo],
            ['เหตุผล', a.reason], ['วันที่เอกสาร', formatDate(a.documentDate)], ['วันที่ลงบัญชี', a.postingDate && formatDate(a.postingDate)], ['ผู้จัดทำ', a.createdBy],
          ]} />
        </section>
        {a.route && <ApprovalPanel key={a.route.id} route={a.route} />}
      </div>
    </>
  )
}
