import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { api, unwrap } from '../api/client'
import { ErrorNote, Loading } from '../components/ui'

export function Login() {
  // API ตอบ 404 เมื่อไม่ได้เปิดโหมดเครื่องพัฒนา หน้านี้จึงแสดงปุ่ม SSO แทน
  const users = useQuery({ queryKey: ['dev-users'], queryFn: () => unwrap(api.GET('/api/v1/auth/dev-users')), retry: false })
  return (
    <main className="login">
      <h1>ECMS</h1>
      <p>ระบบบริหารจัดการงานก่อสร้างครบวงจร</p>
      {users.isPending ? <Loading /> : users.data ? <DevLogin users={users.data} /> : <a className="button primary" href="/api/v1/auth/login">เข้าสู่ระบบด้วยบัญชีองค์กร</a>}
    </main>
  )
}

function DevLogin({ users }: { users: { id: string; name: string; role: string }[] }) {
  const client = useQueryClient()
  const [userId, setUserId] = useState(users[0]?.id ?? '')
  const [mfa, setMfa] = useState(true)
  const login = useMutation({
    mutationFn: () => unwrap(api.POST('/api/v1/auth/dev-login', { body: { userId, mfa } })),
    onSuccess: () => client.resetQueries(),
  })
  return (
    <form onSubmit={(e) => { e.preventDefault(); login.mutate() }}>
      <p className="note warn">โหมดเครื่องพัฒนา ใช้ข้อมูลสมมติและไม่ตรวจรหัสผ่าน</p>
      <label>
        เข้าใช้งานเป็น
        <select value={userId} onChange={(e) => setUserId(e.target.value)}>
          {users.map((u) => <option key={u.id} value={u.id}>{u.name} · {u.role}</option>)}
        </select>
      </label>
      <label className="check">
        <input type="checkbox" checked={mfa} onChange={(e) => setMfa(e.target.checked)} />
        ยืนยันตัวตนแบบ MFA แล้ว
      </label>
      <ErrorNote error={login.error} />
      <button type="submit" className="primary" disabled={login.isPending}>เข้าสู่ระบบ</button>
    </form>
  )
}
