import { useNavigate } from 'react-router'
import { api, unwrap } from '../../api/client'
import { PageHeader } from '../../components/ui'
import { UserForm } from './UserForm'

export function UserNewPage() {
  const navigate = useNavigate()
  return (
    <>
      <PageHeader title="เพิ่มผู้ใช้" detail="บันทึกแล้วกำหนดบทบาทได้ในหน้าถัดไป" />
      <UserForm submit="เพิ่มผู้ใช้" onSaved={(u) => void navigate(`/settings/users/${u.id}`)}
        request={(body, key) => unwrap(api.POST('/api/v1/settings/users', { params: { header: { 'Idempotency-Key': key } }, body }))} />
    </>
  )
}
