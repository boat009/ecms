import { useQuery } from '@tanstack/react-query'
import { api, unwrap } from '../api/client'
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
  const projects = useQuery({ queryKey: ['projects'], queryFn: () => unwrap(api.GET('/api/v1/projects')) })
  const wbs = useQuery({
    queryKey: ['wbs', projectId],
    queryFn: () => unwrap(api.GET('/api/v1/projects/{id}/wbs', { params: { path: { id: projectId } } })),
    enabled: projectId !== '',
  })
  return (
    <>
      <ErrorNote error={projects.error ?? wbs.error} />
      <Field label={`${prefix}โครงการ`} error={fields[names.projectId]}>
        <select value={projectId} onChange={(e) => onChange({ projectId: e.target.value, wbsId: '' })} required>
          <option value="">เลือกโครงการ</option>
          {projects.data?.map((p) => <option key={p.id} value={p.id}>{p.code} {p.name}</option>)}
        </select>
      </Field>
      <Field label={`${prefix}WBS`} error={fields[names.wbsId]}>
        <select value={wbsId} onChange={(e) => onChange({ projectId, wbsId: e.target.value })} disabled={!projectId} required>
          <option value="">{projectId ? 'เลือก WBS' : 'เลือกโครงการก่อน'}</option>
          {wbs.data?.map((w) => <option key={w.id} value={w.id}>{w.code} {w.name}</option>)}
        </select>
      </Field>
    </>
  )
}
