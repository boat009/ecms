import { useState } from 'react'
import { Link, useParams } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Photos } from '../../components/Photos'
import { Details } from '../../components/Table'
import { ErrorNote, Field, Loading, PageHeader, Status } from '../../components/ui'
import { formatDateTime } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { INSPECTION_PURPOSES, useInspection } from './inspectionData'

export function InspectionPage() {
  const { id = '' } = useParams()
  const me = useMe()
  const { data: i, error } = useInspection(id)
  const params = { path: { id } }
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/inspections/{id}/submit', { params, body: { version } })))
  if (error) return <ErrorNote error={error} />
  if (!i) return <Loading />
  return (
    <>
      <PageHeader title={i.docNo} detail={<>{INSPECTION_PURPOSES[i.purpose]} <Status value={i.status} /></>}
        actions={
          <>
            {i.actions.includes('EDIT') && <Link className="button" to="edit">แก้ไข</Link>}
            {i.actions.includes('SUBMIT') && <button type="button" className="primary" disabled={submit.isPending} onClick={() => submit.mutate(i.version)}>ส่งอนุมัติ</button>}
          </>
        } />
      <ErrorNote error={submit.error} withFields />
      {i.actions.includes('CLOSE_NCR') && <CloseNcrForm id={i.id} version={i.version} />}
      <div className="columns">
        <div className="stack">
          <section className="card">
            <Details items={[
              ['โครงการ', `${i.projectCode} ${i.projectName}`], ['สิ่งที่ตรวจ', i.description],
              ['สัญญา', i.contractId && (can(me, 'subcon_contract', 'READ') ? <Link to={`/subcontracts/${i.contractId}`}>{i.contractDocNo}</Link> : i.contractDocNo)], ['ผู้รับเหมา', i.vendorName], ['WBS', i.wbsCode],
              ['ผลตรวจ', i.result && (i.result === 'PASSED' ? 'ผ่าน' : 'ไม่ผ่าน')], ['ผู้ตรวจ', i.inspectedBy], ['ตรวจเมื่อ', i.inspectedAt && formatDateTime(i.inspectedAt)], ['บันทึก', i.note],
            ]} />
          </section>
          {i.ncr && (
            <section className="card">
              <h2>NCR</h2>
              <Details items={[
                ['สิ่งที่ต้องแก้ไข', i.ncr.description], ['เปิดเมื่อ', formatDateTime(i.ncr.openedAt)], ['การแก้ไข', i.ncr.correctiveAction],
                ['ปิดโดย', i.ncr.closedBy], ['ปิดเมื่อ', i.ncr.closedAt && formatDateTime(i.ncr.closedAt)],
              ]} />
            </section>
          )}
        </div>
        {i.route && <ApprovalPanel key={i.route.id} route={i.route} />}
      </div>
      <Photos base={`inspections/${i.id}`} photos={i.photos} caption={() => i.description} empty="ยังไม่มีรูปถ่าย รูปต้องถ่ายจากกล้องในแอปมือถือ" />
    </>
  )
}

function CloseNcrForm({ id, version }: { id: string; version: number }) {
  const [correctiveAction, setCorrectiveAction] = useState('')
  const close = useAction(() => unwrap(api.POST('/api/v1/inspections/{id}/close-ncr', { params: { path: { id } }, body: { correctiveAction, version } })))
  return (
    <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); close.mutate() }}>
      <h2>ตรวจซ้ำและปิด NCR</h2>
      <ErrorNote error={close.error} withFields />
      <Field label="การแก้ไขที่ทำแล้ว"><textarea rows={2} value={correctiveAction} onChange={(e) => setCorrectiveAction(e.target.value)} required /></Field>
      <div className="actions"><button type="submit" className="primary" disabled={close.isPending || !correctiveAction.trim()}>ปิด NCR</button></div>
    </form>
  )
}
