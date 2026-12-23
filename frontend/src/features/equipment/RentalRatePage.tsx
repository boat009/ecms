import { Link, useParams } from 'react-router'
import { api, unwrap } from '../../api/client'
import { Details } from '../../components/Table'
import { ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatDate, formatPrice } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { useRentalRate } from './equipmentData'

export function RentalRatePage() {
  const { id = '' } = useParams()
  const { data: r, error } = useRentalRate(id)
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/rental-rates/{id}/submit', { params: { path: { id } }, body: { version } })))
  if (error) return <ErrorNote error={error} />
  if (!r) return <Loading />
  return (
    <>
      <PageHeader title={r.docNo} detail={<>อัตราค่าเช่าอุปกรณ์ <Status value={r.status} /></>}
        actions={r.canEdit && (
          <>
            <Link className="button" to="edit">แก้ไข</Link>
            <button type="button" className="primary" disabled={submit.isPending} onClick={() => submit.mutate(r.version)}>ส่งอนุมัติ</button>
          </>
        )} />
      <ErrorNote error={submit.error} withFields />
      <div className="columns">
        <section className="card">
          <Details items={[
            ['อุปกรณ์', `${r.itemCode} ${r.itemName}`], ['ใช้ตั้งแต่', formatDate(r.effectiveFrom)], ['ผู้เสนอ', r.createdBy], ['ค่าเสื่อมต่อวัน', `${formatPrice(r.depreciation)} บาท`],
            ['ค่าบำรุงรักษาต่อวัน', `${formatPrice(r.maintenance)} บาท`], [`ค่าเช่าต่อ${r.unit}ต่อวัน`, `${formatPrice(r.ratePerDay)} บาท`],
          ]} />
        </section>
        {r.route && <ApprovalPanel key={r.route.id} route={r.route} />}
      </div>
    </>
  )
}
