import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { Details } from '../../components/Table'
import { ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht, formatDate } from '../../lib/format'
import { useAction, useSave } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { ReleaseForm } from './ReleaseForm'

export function ReleasePage() {
  const { id = '' } = useParams()
  const [editing, setEditing] = useState(false)
  const params = { path: { id } }
  const { data: r, error } = useQuery({ queryKey: ['retention-release', id], queryFn: () => unwrap(api.GET('/api/v1/retention-releases/{id}', { params })) })
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/retention-releases/{id}/submit', { params, body: { version } })))
  const edit = useSave((body: Schemas['RetentionReleaseInput']) => unwrap(api.PUT('/api/v1/retention-releases/{id}', { params, body: { ...body, version: r?.version ?? 0 } })), () => setEditing(false))
  if (error) return <ErrorNote error={error} />
  if (!r) return <Loading />
  return (
    <>
      <PageHeader title={r.docNo} detail={<>คืนเงินประกันผลงาน <Status value={r.status} /></>}
        actions={r.canEdit && !editing && (
          <>
            <button type="button" onClick={() => setEditing(true)}>แก้ไข</button>
            <button type="button" className="primary" disabled={submit.isPending} onClick={() => submit.mutate(r.version)}>ส่งอนุมัติ</button>
          </>
        )} />
      <ErrorNote error={submit.error} withFields />
      {editing && <ReleaseForm initial={r} form={edit} onClose={() => setEditing(false)} />}
      <div className="columns">
        <section className="card">
          <Details items={[
            ['สัญญา', <Link to={`/subcontracts/${r.contractId}`}>{r.contractDocNo}</Link>], ['ผู้รับเหมา', r.vendorName], ['โครงการ', r.projectCode],
            ['จำนวนที่คืน', `${formatBaht(r.amount)} บาท`], ['สิ้นสุดระยะรับประกัน', r.warrantyUntil && formatDate(r.warrantyUntil)], ['ผู้จัดทำ', r.createdBy], ['หมายเหตุ', r.note],
          ]} />
        </section>
        {r.route && <ApprovalPanel key={r.route.id} route={r.route} />}
      </div>
    </>
  )
}
