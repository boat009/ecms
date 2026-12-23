import { Link, useParams } from 'react-router'
import { api, unwrap } from '../../api/client'
import { Details } from '../../components/Table'
import { ErrorNote, Flags, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht, formatDate, formatQty } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { LOSS_KINDS, useLoss } from './equipmentData'

export function LossPage() {
  const { id = '' } = useParams()
  const { data: l, error } = useLoss(id)
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/equipment-losses/{id}/submit', { params: { path: { id } }, body: { version } })))
  if (error) return <ErrorNote error={error} />
  if (!l) return <Loading />
  return (
    <>
      <PageHeader title={l.docNo} detail={<>อุปกรณ์{LOSS_KINDS[l.kind]} <Status value={l.status} /> <Flags tags={l.route?.tags ?? []} /></>}
        actions={l.canEdit && (
          <>
            <Link className="button" to="edit">แก้ไข</Link>
            <button type="button" className="primary" disabled={submit.isPending} onClick={() => submit.mutate(l.version)}>ส่งอนุมัติ</button>
          </>
        )} />
      <ErrorNote error={submit.error} withFields />
      <div className="columns">
        <section className="card">
          <Details items={[
            ['โครงการ', `${l.projectCode} ${l.projectName}`], ['อุปกรณ์', `${l.itemCode} ${l.itemName}`], ['จำนวน', `${formatQty(l.qty)} ${l.unit}`],
            [l.kind === 'LOST' ? 'มูลค่าตามบัญชี' : 'ค่าซ่อม', l.amount && `${formatBaht(l.amount)} บาท`], ['วันที่พบ', formatDate(l.foundOn)], ['ผู้รายงาน', l.createdBy], ['เหตุการณ์', l.reason],
          ]} />
        </section>
        {l.route && <ApprovalPanel key={l.route.id} route={l.route} />}
      </div>
    </>
  )
}
