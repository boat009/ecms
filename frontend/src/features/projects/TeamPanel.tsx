import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { api, unwrap } from '../../api/client'
import { Empty, ErrorNote, Field, Loading } from '../../components/ui'
import { useAction } from '../../lib/useSave'

export function TeamPanel({ projectId }: { projectId: string }) {
  const path = { id: projectId }
  const team = useQuery({ queryKey: ['team', projectId], queryFn: () => unwrap(api.GET('/api/v1/projects/{id}/team', { params: { path } })) })
  const [candidate, setCandidate] = useState('')
  const add = useAction((body: { userId: string; roleCode: string }) => unwrap(api.POST('/api/v1/projects/{id}/team', { params: { path }, body })))
  const remove = useAction((m: { userId: string; roleCode: string }) =>
    unwrap(api.DELETE('/api/v1/projects/{id}/team/{userId}/{role}', { params: { path: { ...path, userId: m.userId, role: m.roleCode } } })))
  if (team.error) return <section className="card"><ErrorNote error={team.error} /></section>
  if (!team.data) return <Loading />
  const { members, candidates, canManage } = team.data
  const key = (m: { userId: string; roleCode: string }) => `${m.userId}/${m.roleCode}`
  const chosen = candidates.find((c) => key(c) === candidate)

  return (
    <section className="card">
      <h2>ทีมหน้างาน</h2>
      <ErrorNote error={add.error ?? remove.error} withFields />
      {members.length === 0 && <Empty>{canManage ? 'ยังไม่มีทีม เลือกพนักงานด้านล่างเพื่อเพิ่ม' : 'PM ยังไม่ได้จัดทีม'}</Empty>}
      {members.length > 0 && (
        <div className="table-wrap">
          <table>
            <tbody>
              {members.map((m) => (
                <tr key={key(m)}>
                  <td>{m.name}<div className="muted">{m.role}</div></td>
                  {canManage && <td className="num"><button type="button" disabled={remove.isPending} aria-label={`นำ ${m.name} ออกจากทีม`} onClick={() => remove.mutate(m)}>นำออก</button></td>}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {canManage && (
        <form className="filters" onSubmit={(e) => { e.preventDefault(); if (chosen) add.mutate({ userId: chosen.userId, roleCode: chosen.roleCode }) }}>
          <Field label="เพิ่มสมาชิก">
            <select value={chosen ? candidate : ''} onChange={(e) => setCandidate(e.target.value)}>
              <option value="">เลือกพนักงาน</option>
              {candidates.map((c) => <option key={key(c)} value={key(c)}>{c.name} ({c.role})</option>)}
            </select>
          </Field>
          <button type="submit" disabled={!chosen || add.isPending}>เพิ่ม</button>
        </form>
      )}
    </section>
  )
}
