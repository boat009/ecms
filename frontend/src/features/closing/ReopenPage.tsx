import { useQuery } from '@tanstack/react-query'
import { Link, useParams } from 'react-router'
import { api, unwrap } from '../../api/client'
import { Details } from '../../components/Table'
import { ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatDateTime, formatMonth } from '../../lib/format'
import { ApprovalPanel } from '../approvals/ApprovalPanel'

export function ReopenPage() {
  const { id = '' } = useParams()
  const { data: r, error } = useQuery({ queryKey: ['reopen', id], queryFn: () => unwrap(api.GET('/api/v1/period-reopens/{id}', { params: { path: { id } } })) })
  if (error) return <ErrorNote error={error} />
  if (!r) return <Loading />
  return (
    <>
      <PageHeader title={`ขอเปิดงวด ${formatMonth(r.period)}`} detail={<Status value={r.status} />} actions={<Link className="button" to={`/closing/${r.period}`}>ดูงวด</Link>} />
      <div className="columns">
        <section className="card">
          <Details items={[['เหตุผล', r.reason], ['ผู้ขอ', r.createdBy], ['ขอเมื่อ', formatDateTime(r.createdAt)]]} />
          <p className="muted">เมื่ออนุมัติครบ เอกสารที่มีวันที่ในงวดนี้จะลงบัญชีในงวดนี้ได้จนกว่าจะปิดอีกครั้ง</p>
        </section>
        {r.route && <ApprovalPanel key={r.route.id} route={r.route} />}
      </div>
    </>
  )
}
