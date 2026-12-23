import { Link, useParams } from 'react-router'
import { api, unwrap } from '../../api/client'
import { Details } from '../../components/Table'
import { ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { useHQBudget } from './hqBudgetData'

export function HQBudgetPage() {
  const { id = '' } = useParams()
  const { data: b, error } = useHQBudget(id)
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/hq-budgets/{id}/submit', { params: { path: { id } }, body: { version } })))
  if (error) return <ErrorNote error={error} />
  if (!b) return <Loading />
  return (
    <>
      <PageHeader title={`งบคลังกลาง ปี ${b.year + 543}`} detail={<Status value={b.status} />}
        actions={b.canEdit && (
          <>
            <Link className="button" to="edit">แก้ไข</Link>
            <button type="button" className="primary" disabled={submit.isPending} onClick={() => submit.mutate(b.version)}>ส่งอนุมัติ</button>
          </>
        )} />
      <ErrorNote error={submit.error} withFields />
      <div className="columns">
        <section className="card">
          <Details items={[['วงเงิน', `${formatBaht(b.amount)} บาท`], ['ใช้ไปแล้ว', `${formatBaht(b.consumed)} บาท`], ['คงเหลือ', `${formatBaht(b.remaining)} บาท`], ['ผู้เสนอ', b.createdBy]]} />
        </section>
        {b.route && <ApprovalPanel key={b.route.id} route={b.route} />}
      </div>
    </>
  )
}
