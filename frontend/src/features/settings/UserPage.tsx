import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { ReasonForm } from '../../components/ReasonForm'
import { Details } from '../../components/Table'
import { ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatDateTime } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { TIERS, useRoles } from './settingsData'
import { UserForm } from './UserForm'

type User = Schemas['UserAccount']

export function UserPage() {
  const { id = '' } = useParams()
  const me = useMe()
  const { data: u, error } = useQuery({ queryKey: ['users', id], queryFn: () => unwrap(api.GET('/api/v1/settings/users/{id}', { params: { path: { id } } })) })
  const [asking, setAsking] = useState(false)
  const status = useAction((body: { status: 'ACTIVE' | 'SUSPENDED'; reason: string; version: number }) => unwrap(api.PUT('/api/v1/settings/users/{id}/status', { params: { path: { id } }, body })))
  if (error) return <ErrorNote error={error} />
  if (!u) return <Loading />
  const editable = can(me, 'settings', 'UPDATE') && !u.isSelf
  const enabling = u.status !== 'ACTIVE'
  const profile = [u.name, u.email, u.employeeId, u.ssoSubject, u.holdsBankToken].join()
  return (
    <>
      <PageHeader title={u.name} detail={<>{u.email} <Status value={u.status} /></>}
        actions={
          <>
            <Link className="button" to="/settings/users">ผู้ใช้ทั้งหมด</Link>
            {editable && !asking && <button type="button" className={enabling ? '' : 'danger'} onClick={() => { status.reset(); setAsking(true) }}>{enabling ? 'เปิดใช้บัญชี' : 'ระงับบัญชี'}</button>}
          </>
        } />
      {u.isSelf && <p className="note">นี่คือบัญชีของคุณ ผู้ดูแลระบบคนอื่นต้องเป็นผู้แก้ไข</p>}
      {asking && (
        <ReasonForm title={enabling ? 'เปิดใช้บัญชี' : 'ระงับบัญชี'} confirm={enabling ? 'เปิดใช้' : 'ระงับ'} isPending={status.isPending} error={status.error} onClose={() => setAsking(false)}
          detail={enabling
            ? u.status === 'TERMINATED' ? 'พนักงานที่กลับมาทำงานต้องกำหนดบทบาทใหม่ทั้งหมด' : 'ผู้ใช้กลับมาใช้งานได้ด้วยบทบาทเดิม'
            : 'ผู้ใช้ออกจากระบบทันที เอกสารที่รออนุมัติย้ายไปหาผู้แทนหรือระดับถัดไป'}
          onConfirm={(reason) => status.mutate({ status: enabling ? 'ACTIVE' : 'SUSPENDED', reason, version: u.version }, { onSuccess: () => setAsking(false) })} />
      )}
      <div className="columns">
        <div className="stack">
          {editable && <UserForm key={profile} existing={u} submit="บันทึกข้อมูลบัญชี" onSaved={() => undefined}
            request={(body) => unwrap(api.PUT('/api/v1/settings/users/{id}', { params: { path: { id } }, body: { ...body, version: u.version } }))} />}
          <RolesForm key={u.roles.map((r) => r.code).join()} user={u} editable={editable && u.status !== 'TERMINATED'} />
        </div>
        <section className="card">
          <h2>การใช้งาน</h2>
          <Details items={[
            ['รหัสพนักงาน', u.employeeId], ['บัญชี SSO', u.ssoLinked ? 'ผูกแล้ว' : 'ยังไม่ผูก จึงเข้าใช้ไม่ได้'], ['ใช้งานล่าสุด', u.lastSeenAt ? formatDateTime(u.lastSeenAt) : 'ไม่เคยเข้าใช้'],
            ['Token ธนาคาร', u.holdsBankToken && 'ถืออยู่'], ['ดูแลโครงการ', u.leads.join(', ')], ['ผู้อนุมัติหลักของ', u.roles.filter((r) => r.primary).map((r) => r.name).join(', ')],
          ]} />
        </section>
      </div>
    </>
  )
}

function RolesForm({ user: u, editable }: { user: User; editable: boolean }) {
  const roles = useRoles()
  const held = u.roles.map((r) => r.code)
  const [chosen, setChosen] = useState(held)
  const save = useAction((body: { roles: string[]; version: number }) => unwrap(api.PUT('/api/v1/settings/users/{id}/roles', { params: { path: { id: u.id } }, body })))
  if (roles.error) return <ErrorNote error={roles.error} />
  if (!roles.data) return <Loading />
  if (!editable) return <section className="card"><h2>บทบาท</h2>{u.roles.length ? <ul className="plain">{u.roles.map((r) => <li key={r.code}>{r.name}</li>)}</ul> : <p className="muted">ยังไม่มีบทบาท</p>}</section>
  const dirty = chosen.length !== held.length || chosen.some((c) => !held.includes(c))
  return (
    <form className="card" onSubmit={(e) => { e.preventDefault(); save.mutate({ roles: chosen, version: u.version }) }}>
      <h2>บทบาท</h2>
      <p className="muted">ผู้ดูแลระบบถือบทบาทอื่นร่วมไม่ได้ (SOD-10) ผู้ถือ Token ธนาคารถือบทบาทที่อนุมัติบัญชีคู่ค้าหรือส่งไฟล์จ่ายไม่ได้ (SOD-09)</p>
      <ErrorNote error={save.error} withFields />
      {Object.entries(TIERS).map(([tier, label]) => (
        <fieldset key={tier} className="wide-set">
          <legend>{label}</legend>
          <div className="checks">
            {roles.data.filter((r) => r.tier === tier).map((r) => (
              <label key={r.code} className="check">
                <input type="checkbox" checked={chosen.includes(r.code)} onChange={(e) => setChosen(e.target.checked ? [...chosen, r.code] : chosen.filter((c) => c !== r.code))} />
                {r.name}
              </label>
            ))}
          </div>
        </fieldset>
      ))}
      <button type="submit" className="primary fit" disabled={save.isPending || !dirty}>บันทึกบทบาท</button>
    </form>
  )
}
