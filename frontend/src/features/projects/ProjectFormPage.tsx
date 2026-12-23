import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { useMe } from '../../app/auth'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { useSave } from '../../lib/useSave'
import { useLeads, useProject } from './useProjects'

export function ProjectFormPage() {
  const { id } = useParams()
  const existing = useProject(id)
  if (existing.error) return <ErrorNote error={existing.error} />
  if (id && !existing.data) return <Loading />
  return <ProjectForm key={id ?? 'new'} existing={existing.data} />
}

function ProjectForm({ existing }: { existing: Schemas['Project'] | undefined }) {
  const navigate = useNavigate()
  const me = useMe()
  const leads = useLeads()
  const [body, setBody] = useState<Schemas['ProjectInput']>({
    code: existing?.code ?? '', name: existing?.name ?? '', clientName: existing?.clientName ?? '',
    startDate: existing?.startDate ?? '', endDate: existing?.endDate ?? '', seniorPmId: existing?.seniorPmId ?? (me.roles.some((r) => r.code === 'SENIOR_PM') ? me.id : ''),
  })
  const set = (change: Partial<typeof body>) => setBody({ ...body, ...change })
  const { save, isPending, error, fields } = useSave(
    (input: typeof body, key) =>
      existing
        ? unwrap(api.PUT('/api/v1/projects/{id}', { params: { path: { id: existing.id } }, body: { ...input, version: existing.version } }))
        : unwrap(api.POST('/api/v1/projects', { params: { header: { 'Idempotency-Key': key } }, body: input })),
    (saved) => void navigate(`/projects/${saved.id}`),
  )
  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${existing.code}` : 'เปิดโครงการ'} detail={!existing && 'บันทึกแล้วเลือก PM ได้ในหน้าถัดไป'} />
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save(body) }}>
        <ErrorNote error={leads.error ?? error} />
        <div className="grid">
          <Field label="รหัสโครงการ" error={fields.code} hint="A-Z, 0-9 และขีดกลาง เปลี่ยนภายหลังไม่ได้">
            <input value={body.code} onChange={(e) => set({ code: e.target.value.toUpperCase() })} disabled={!!existing} />
          </Field>
          <Field label="ชื่อโครงการ" error={fields.name}><input value={body.name} onChange={(e) => set({ name: e.target.value })} /></Field>
          <Field label="ลูกค้า" error={fields.clientName}><input value={body.clientName} onChange={(e) => set({ clientName: e.target.value })} /></Field>
          <Field label="Senior PM" error={fields.seniorPmId}>
            <select value={body.seniorPmId} onChange={(e) => set({ seniorPmId: e.target.value })}>
              <option value="">เลือก Senior PM</option>
              {leads.data?.seniorPms.map((l) => <option key={l.id} value={l.id}>{l.name}</option>)}
            </select>
          </Field>
          <Field label="วันเริ่มงาน" error={fields.startDate}><input type="date" value={body.startDate} onChange={(e) => set({ startDate: e.target.value })} /></Field>
          <Field label="วันสิ้นสุด" error={fields.endDate}><input type="date" value={body.endDate} onChange={(e) => set({ endDate: e.target.value })} /></Field>
        </div>
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !body.seniorPmId}>บันทึก</button>
          <Link className="button" to={existing ? `/projects/${existing.id}` : '/projects'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
