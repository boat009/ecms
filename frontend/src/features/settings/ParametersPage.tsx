import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Table } from '../../components/Table'
import { ErrorNote, Field, Loading, PageHeader, Status } from '../../components/ui'
import { formatDate, formatDateTime } from '../../lib/format'
import { useSave } from '../../lib/useSave'
import { fromDraft, ParameterInput, parameterHint, ParameterValue, toDraft } from './ParameterValue'
import { useRoleName } from './settingsData'

type Parameter = Schemas['ControlParameter']

export function ParametersPage() {
  const editable = can(useMe(), 'settings', 'UPDATE')
  const roleName = useRoleName()
  const [editing, setEditing] = useState('')
  const { data, error } = useQuery({ queryKey: ['parameters'], queryFn: () => unwrap(api.GET('/api/v1/settings/parameters')) })
  const history = useQuery({ queryKey: ['parameter-changes'], queryFn: () => unwrap(api.GET('/api/v1/settings/parameter-changes')) })
  if (error) return <ErrorNote error={error} />
  if (!data) return <Loading />
  return (
    <>
      <PageHeader title="พารามิเตอร์ควบคุม" detail="ผู้ดูแลระบบเสนอค่าใหม่ MD อนุมัติแล้วมีผลทันที" />
      <div className="cards">
        {data.map((p) => (
          <section key={p.key} className="card">
            <div>
              <h2>{p.name}</h2>
              <p className="muted">{parameterHint(p.key)}</p>
            </div>
            {editing === p.key
              ? <ParameterForm parameter={p} roleName={roleName} onClose={() => setEditing('')} />
              : <ParameterValue name={p.key} kind={p.kind} value={p.value} roleName={roleName} />}
            {p.approvedBy && <p className="muted">อนุมัติโดย {p.approvedBy} เมื่อ {formatDate(p.updatedAt)}</p>}
            {p.pendingId && <p className="note warn">{p.pendingFrom} เสนอค่าใหม่ รอ MD อนุมัติ <Link to={`changes/${p.pendingId}`}>{p.pendingNo}</Link></p>}
            {editable && !p.pendingId && editing !== p.key && <button type="button" className="fit" aria-label={`เสนอแก้ไข ${p.name}`} onClick={() => setEditing(p.key)}>เสนอแก้ไข</button>}
          </section>
        ))}
      </div>
      <h2>ประวัติการแก้ไข</h2>
      <ErrorNote error={history.error} />
      {history.data?.length === 0 && <p className="muted">ยังไม่เคยแก้ไข</p>}
      {!!history.data?.length && (
        <Table rows={history.data} rowKey={(c) => c.id} columns={[
          { head: 'เลขที่', cell: (c) => <Link to={`changes/${c.id}`}>{c.docNo}</Link> },
          { head: 'พารามิเตอร์', cell: (c) => <>{c.name}<div className="muted">{c.reason}</div></> },
          { head: 'ผู้เสนอ', cell: (c) => <>{c.createdBy}<div className="muted">{formatDateTime(c.createdAt)}</div></> },
          { head: 'สถานะ', cell: (c) => <Status value={c.status} /> },
        ]} />
      )}
    </>
  )
}

function ParameterForm({ parameter: p, roleName, onClose }: { parameter: Parameter; roleName: (code: string) => string; onClose: () => void }) {
  const navigate = useNavigate()
  const [initial] = useState(() => toDraft(p.kind, p.value))
  const [draft, setDraft] = useState(initial)
  const [reason, setReason] = useState('')
  const { save, isPending, error, fields } = useSave(
    (body: Schemas['ParameterChangeInput'], key) => unwrap(api.POST('/api/v1/settings/parameter-changes', { params: { header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`changes/${saved.id}`),
  )
  const complete = Object.values(draft).every(Boolean) && Object.keys(draft).some((k) => draft[k] !== initial[k])
  return (
    <form className="stack" noValidate onSubmit={(e) => { e.preventDefault(); save({ key: p.key, value: fromDraft(p.kind, draft), reason }) }}>
      <ErrorNote error={error} />
      <ParameterInput parameter={p} draft={draft} error={fields.value} onChange={setDraft} roleName={roleName} />
      <Field label="เหตุผล" error={fields.reason}><textarea rows={2} value={reason} onChange={(e) => setReason(e.target.value)} /></Field>
      <div className="actions">
        <button type="submit" className="primary" disabled={isPending || !complete || !reason.trim()}>ส่งให้ MD อนุมัติ</button>
        <button type="button" onClick={onClose}>ยกเลิก</button>
      </div>
    </form>
  )
}
