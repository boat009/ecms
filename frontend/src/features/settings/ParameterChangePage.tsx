import { useQuery } from '@tanstack/react-query'
import { Link, useParams } from 'react-router'
import { api, unwrap } from '../../api/client'
import { Details } from '../../components/Table'
import { ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatDateTime } from '../../lib/format'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { parameterHint, ParameterValue } from './ParameterValue'
import { useRoleName } from './settingsData'

export function ParameterChangePage() {
  const { id = '' } = useParams()
  const roleName = useRoleName()
  const { data: c, error } = useQuery({ queryKey: ['parameter-changes', id], queryFn: () => unwrap(api.GET('/api/v1/settings/parameter-changes/{id}', { params: { path: { id } } })) })
  if (error) return <ErrorNote error={error} />
  if (!c) return <Loading />
  const value = (v: typeof c.oldValue) => <ParameterValue name={c.key} kind={c.kind} value={v} roleName={roleName} />
  return (
    <>
      <PageHeader title={c.docNo} detail={<>แก้พารามิเตอร์ <Status value={c.status} /></>} actions={<Link className="button" to="/settings/parameters">พารามิเตอร์ทั้งหมด</Link>} />
      <div className="columns">
        <div className="stack">
          <section className="card">
            <h2>{c.name}</h2>
            <p className="muted">{parameterHint(c.key)}</p>
            <Details items={[['เหตุผล', c.reason], ['ผู้เสนอ', c.createdBy], ['เสนอเมื่อ', formatDateTime(c.createdAt)]]} />
          </section>
          <div className="compare">
            <section className="card"><h2>ค่าเดิม</h2>{value(c.oldValue)}</section>
            <section className="card"><h2>ค่าใหม่</h2>{value(c.newValue)}</section>
          </div>
        </div>
        {c.route && <ApprovalPanel key={c.route.id} route={c.route} />}
      </div>
    </>
  )
}
