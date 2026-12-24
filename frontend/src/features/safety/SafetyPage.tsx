import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useParams } from 'react-router'
import { api, unwrap } from '../../api/client'
import { Photos } from '../../components/Photos'
import { Details } from '../../components/Table'
import { ErrorNote, Field, Loading, PageHeader, Status } from '../../components/ui'
import { formatDate, formatDateTime } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { RISK_LEVELS } from './riskLevels'

export function SafetyPage() {
  const { id = '' } = useParams()
  const { data: s, error } = useQuery({ queryKey: ['safety-report', id], queryFn: () => unwrap(api.GET('/api/v1/safety-reports/{id}', { params: { path: { id } } })) })
  if (error) return <ErrorNote error={error} />
  if (!s) return <Loading />
  const [risk, tone] = RISK_LEVELS[s.riskLevel]
  return (
    <>
      <PageHeader title={s.docNo} detail={<>จุดเสี่ยง <span className={`tag ${tone}`}>ความเสี่ยง{risk}</span> <Status value={s.status} /></>} />
      {s.canResolve && <ResolveForm id={s.id} />}
      <section className="card">
        <Details items={[
          ['โครงการ', `${s.projectCode} ${s.projectName}`], ['วันที่พบ', formatDate(s.reportDate)], ['จุดที่พบ', s.location], ['ผู้รายงาน', s.createdBy], ['สิ่งที่พบ', s.finding],
          ['การแก้ไข', s.actionTaken], ['ปิดโดย', s.resolvedBy], ['ปิดเมื่อ', s.resolvedAt && formatDateTime(s.resolvedAt)],
        ]} />
      </section>
      <Photos base={`safety-reports/${s.id}`} photos={s.photos} caption={() => s.location} empty="ยังไม่มีรูปถ่าย รูปต้องถ่ายจากกล้องในแอปมือถือ" />
    </>
  )
}

function ResolveForm({ id }: { id: string }) {
  const [actionTaken, setActionTaken] = useState('')
  const resolve = useAction(() => unwrap(api.POST('/api/v1/safety-reports/{id}/resolve', { params: { path: { id } }, body: { actionTaken } })))
  return (
    <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); resolve.mutate() }}>
      <h2>ปิดจุดเสี่ยง</h2>
      <ErrorNote error={resolve.error} withFields />
      <Field label="การแก้ไขที่ทำแล้ว"><textarea rows={2} value={actionTaken} onChange={(e) => setActionTaken(e.target.value)} required /></Field>
      <div className="actions"><button type="submit" className="primary" disabled={resolve.isPending || !actionTaken.trim()}>แก้ไขเรียบร้อยแล้ว</button></div>
    </form>
  )
}
