import { Link } from 'react-router'
import { can, useMe } from '../../app/auth'
import { Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatDateTime } from '../../lib/format'
import { useUsers } from './settingsData'

export function UserListPage() {
  const list = useUsers()
  return (
    <Register title="ผู้ใช้และบทบาท" detail="ทุกการเปลี่ยนแปลงบันทึกใน Audit Log และผู้ตรวจสอบภายในทบทวนทุกไตรมาส"
      actions={
        <>
          <Link className="button" to="/settings/roles">สิทธิ์ของแต่ละบทบาท</Link>
          {can(useMe(), 'settings', 'CREATE') && <Link className="button primary" to="new">เพิ่มผู้ใช้</Link>}
        </>
      }
      list={list} text={(u) => `${u.name} ${u.email} ${u.employeeId} ${u.roles.map((r) => r.name).join(' ')}`} empty="ยังไม่มีผู้ใช้"
      columns={[
        { head: 'ผู้ใช้', cell: (u) => <><Link to={u.id}>{u.name}</Link><div className="muted">{[u.employeeId, u.email].filter(Boolean).join(' · ')}</div></> },
        { head: 'บทบาท', cell: (u) => (u.roles.length ? u.roles.map((r) => <div key={r.code}>{r.name}{r.primary && <> <span className="tag">ผู้อนุมัติหลัก</span></>}</div>) : <span className="tag warn">ยังไม่มีบทบาท</span>) },
        { head: 'ใช้งานล่าสุด', cell: (u) => (u.lastSeenAt ? formatDateTime(u.lastSeenAt) : 'ไม่เคยเข้าใช้') },
        { head: 'สถานะ', cell: (u) => <><Status value={u.status} />{!u.ssoLinked && <div className="muted">ยังไม่ผูกบัญชี SSO</div>}</> },
      ]} />
  )
}
