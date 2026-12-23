import { useProjects, useProjectWbs } from '../features/projects/useProjects'
import { ErrorNote, Field } from './ui'

export interface ProjectWbsValue {
  projectId: string
  wbsId: string
}

/** ช่องเลือกโครงการและ WBS ที่ผู้ใช้เข้าถึงได้ */
export function ProjectWbsFields({ value, onChange, fields, names = { projectId: 'projectId', wbsId: 'wbsId' }, prefix = '' }: {
  value: ProjectWbsValue
  onChange: (value: ProjectWbsValue) => void
  fields: Record<string, string>
  names?: { projectId: string; wbsId: string }
  prefix?: string
}) {
  const { projectId, wbsId } = value
  const wbs = useProjectWbs(projectId)
  return (
    <>
      <ErrorNote error={wbs.error} />
      <ProjectField label={`${prefix}โครงการ`} value={projectId} onChange={(id) => onChange({ projectId: id, wbsId: '' })} error={fields[names.projectId]} />
      <Field label={`${prefix}WBS`} error={fields[names.wbsId]}>
        <select value={wbsId} onChange={(e) => onChange({ projectId, wbsId: e.target.value })} disabled={!projectId} required>
          <option value="">{projectId ? 'เลือก WBS' : 'เลือกโครงการก่อน'}</option>
          {wbs.data?.map((w) => <option key={w.id} value={w.id}>{w.code} {w.name}</option>)}
        </select>
      </Field>
    </>
  )
}

export function ProjectField({ label = 'โครงการ', value, onChange, error, disabled = false }: { label?: string; value: string; onChange: (id: string) => void; error?: string | undefined; disabled?: boolean }) {
  const projects = useProjects()
  return (
    <>
      <ErrorNote error={projects.error} />
      <Field label={label} error={error}>
        <select value={value} disabled={disabled} onChange={(e) => onChange(e.target.value)} required>
          <option value="">เลือกโครงการ</option>
          {projects.data?.map((p) => <option key={p.id} value={p.id}>{p.code} {p.name}</option>)}
        </select>
      </Field>
    </>
  )
}

/** ช่องเลือก WBS ในบรรทัดของฟอร์มที่เลือกโครงการไว้แล้ว */
export function WbsSelect({ projectId, value, onChange }: { projectId: string; value: string; onChange: (id: string) => void }) {
  const wbs = useProjectWbs(projectId)
  return (
    <select value={value} disabled={!projectId} onChange={(e) => onChange(e.target.value)} required>
      <option value="">{projectId ? 'เลือก WBS' : 'เลือกโครงการก่อน'}</option>
      {wbs.data?.map((w) => <option key={w.id} value={w.id}>{w.code} {w.name}</option>)}
    </select>
  )
}
