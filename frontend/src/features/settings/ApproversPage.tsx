import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { api, unwrap, type Schemas } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { useAction } from '../../lib/useSave'
import { useRoleName } from './settingsData'

type Role = Schemas['ApproverRole']

/** มีผู้ถือบทบาทคนเดียวและเป็นผู้อนุมัติหลักอยู่แล้ว จึงไม่มีอะไรให้เลือก */
const needsChoice = (r: Role) => {
  const active = r.holders.filter((h) => h.active)
  return active.length > 1 || (r.usesPrimary && active.some((h) => !h.primary))
}

export function ApproversPage() {
  const editable = can(useMe(), 'settings', 'UPDATE')
  const roleName = useRoleName()
  const [editing, setEditing] = useState('')
  const { data, error } = useQuery({ queryKey: ['approvers'], queryFn: () => unwrap(api.GET('/api/v1/settings/approvers')) })
  if (error) return <ErrorNote error={error} />
  if (!data) return <Loading />
  return (
    <>
      <PageHeader title="ผู้อนุมัติหลักและผู้แทน" detail="เอกสารส่งถึงผู้อนุมัติหลัก ถ้าไม่อยู่หรือมีส่วนได้เสียจะไปหาผู้แทนตามลำดับ แล้วจึงขึ้นระดับถัดไป" />
      <div className="cards">
        {data.map((r) => (
          <section key={r.roleCode} className="card">
            <div><h2>{r.roleName}</h2><p className="muted">ระดับ {r.tier}{r.fallbackRole && ` · ระดับถัดไป ${roleName(r.fallbackRole)}`}</p></div>
            {r.stuck.length > 0 && <p className="note bad" role="alert">ไม่มีผู้แทนอนุมัติ: {r.stuck.join(', ')} โปรดตั้งผู้อนุมัติหลักหรือผู้แทนใหม่</p>}
            {editing === r.roleCode ? <ApproverForm role={r} onClose={() => setEditing('')} /> : <Holders role={r} />}
            {editable && editing !== r.roleCode && needsChoice(r) &&
              <button type="button" className="fit" aria-label={`แก้ไขผู้อนุมัติ ${r.roleName}`} onClick={() => setEditing(r.roleCode)}>แก้ไข</button>}
          </section>
        ))}
      </div>
    </>
  )
}

function Holders({ role: r }: { role: Role }) {
  if (r.holders.length === 0) return <p className="note warn">ยังไม่มีผู้ถือบทบาทนี้</p>
  const name = (id: string) => r.holders.find((h) => h.userId === id)?.name
  return (
    <ul className="plain">
      {r.holders.map((h) => (
        <li key={h.userId}>
          <b>{h.name}</b> {h.primary && <span className="tag ok">ผู้อนุมัติหลัก</span>} {!h.active && <span className="tag bad">ใช้งานไม่ได้</span>}
          <div className="muted">{h.alternates.length ? `ผู้แทน ${h.alternates.map(name).join(' แล้ว ')}` : 'ไม่มีผู้แทน'}</div>
        </li>
      ))}
    </ul>
  )
}

function ApproverForm({ role: r, onClose }: { role: Role; onClose: () => void }) {
  const holders = r.holders.filter((h) => h.active)
  const active = new Set(holders.map((h) => h.userId))
  const [primaryId, setPrimary] = useState(holders.find((h) => h.primary)?.userId ?? '')
  const [alternates, setAlternates] = useState(() => Object.fromEntries(holders.map((h) => [h.userId, h.alternates.filter((id) => active.has(id))])))
  const save = useAction((body: Schemas['ApproverRoleInput']) => unwrap(api.PUT('/api/v1/settings/approvers/{role}', { params: { path: { role: r.roleCode } }, body })))
  return (
    <form className="stack" onSubmit={(e) => { e.preventDefault(); save.mutate({ primaryId: r.usesPrimary ? primaryId : null, alternates: holders.map((h) => ({ userId: h.userId, alternateIds: alternates[h.userId] ?? [] })) }, { onSuccess: onClose }) }}>
      <ErrorNote error={save.error} withFields />
      {r.usesPrimary && (
        <Field label="ผู้อนุมัติหลัก">
          <select value={primaryId} onChange={(e) => setPrimary(e.target.value)}>
            <option value="">เลือกผู้อนุมัติหลัก</option>
            {holders.map((h) => <option key={h.userId} value={h.userId}>{h.name}</option>)}
          </select>
        </Field>
      )}
      {holders.length > 1 && holders.map((h) => {
        const list = alternates[h.userId] ?? []
        const set = (n: number, id: string) => setAlternates({ ...alternates, [h.userId]: [...list.slice(0, n), id, ...list.slice(n + 1)].filter(Boolean) })
        return (
          <fieldset key={h.userId} className="wide-set">
            <legend>ผู้แทนของ {h.name}</legend>
            {[...list, ''].slice(0, holders.length - 1).map((id, n) => (
              <select key={n} aria-label={`ผู้แทนลำดับที่ ${n + 1} ของ ${h.name}`} value={id} onChange={(e) => set(n, e.target.value)}>
                <option value="">{n === list.length ? 'เพิ่มผู้แทน' : 'นำออก'}</option>
                {holders.filter((o) => o.userId !== h.userId && (o.userId === id || !list.includes(o.userId))).map((o) => <option key={o.userId} value={o.userId}>{o.name}</option>)}
              </select>
            ))}
          </fieldset>
        )
      })}
      <div className="actions">
        <button type="submit" className="primary" disabled={save.isPending || (r.usesPrimary && !primaryId)}>บันทึก</button>
        <button type="button" onClick={onClose}>ยกเลิก</button>
      </div>
    </form>
  )
}
