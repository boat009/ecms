import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { Empty, ErrorNote, Loading, PageHeader } from '../../components/ui'
import { notificationPath } from '../../lib/docs'
import { formatDateTime } from '../../lib/format'
import { useAction } from '../../lib/useSave'

export function NotificationsPage() {
  const { data, error } = useQuery({ queryKey: ['notifications'], queryFn: () => unwrap(api.GET('/api/v1/notifications')) })
  const read = useAction((ids: string[]) => unwrap(api.POST('/api/v1/notifications/read', { body: { ids } })))
  return (
    <>
      <PageHeader title="การแจ้งเตือน" detail={data && (data.unread ? `ยังไม่อ่าน ${data.unread} รายการ` : 'อ่านครบแล้ว')}
        actions={!!data?.unread && <button type="button" disabled={read.isPending} onClick={() => read.mutate([])}>ทำเครื่องหมายว่าอ่านทั้งหมด</button>} />
      <ErrorNote error={error ?? read.error} />
      {!data && !error && <Loading />}
      {data?.items.length === 0 && <Empty>ยังไม่มีการแจ้งเตือน</Empty>}
      {!!data?.items.length && (
        <ul className="notices">
          {data.items.map((n) => {
            const path = notificationPath(n)
            const markRead = () => { if (!n.read) read.mutate([n.id]) }
            return (
              <li key={n.id} className={n.read ? '' : 'unread'}>
                <div>
                  {path ? <Link to={path} onClick={markRead}>{n.title}</Link> : n.title}
                  <div className="muted">{!n.read && 'ยังไม่อ่าน · '}{formatDateTime(n.createdAt)}</div>
                </div>
                {!n.read && <button type="button" disabled={read.isPending} aria-label={`อ่านแล้ว ${n.title}`} onClick={markRead}>อ่านแล้ว</button>}
              </li>
            )
          })}
        </ul>
      )}
    </>
  )
}
