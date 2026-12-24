import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Table } from '../../components/Table'
import { Empty, ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { formatDate, formatDateTime } from '../../lib/format'
import { useAction } from '../../lib/useSave'

export function AccessReviewPage() {
  const me = useMe()
  const canOpen = can(me, 'settings', 'READ')
  const { data, error } = useQuery({ queryKey: ['access-reviews'], queryFn: () => unwrap(api.GET('/api/v1/access-reviews')) })
  const [wanted, setWanted] = useState('')
  const [text, setText] = useState('')
  const decide = useAction(({ id, decision }: { id: string; decision: 'KEEP' | 'REVOKE' }) => unwrap(api.POST('/api/v1/access-reviews/{id}/decide', { params: { path: { id } }, body: { decision } })))
  if (error) return <ErrorNote error={error} />
  if (!data) return <Loading />
  const quarters = [...new Set(data.map((x) => x.quarter))]
  const quarter = wanted || quarters[0]
  const inQuarter = data.filter((x) => x.quarter === quarter)
  const rows = inQuarter.filter((x) => `${x.userName} ${x.roleName} ${x.employeeId}`.toLowerCase().includes(text.trim().toLowerCase()))
  const left = inQuarter.filter((x) => !x.decision).length
  return (
    <>
      <PageHeader title="ทบทวนสิทธิ์ผู้ใช้" detail={quarter && `รอบ ${quarter} เหลือ ${left} จาก ${inQuarter.length} สิทธิ์ ผลให้ถอนจะแจ้งผู้ดูแลระบบ`} />
      <ErrorNote error={decide.error} />
      {quarters.length === 0 && <Empty>ยังไม่ถึงรอบทบทวน ระบบเปิดรอบใหม่ทุกต้นไตรมาส</Empty>}
      {quarters.length > 0 && (
        <>
          <div className="filters">
            <Field label="รอบ"><select value={quarter} onChange={(e) => setWanted(e.target.value)}>{quarters.map((q) => <option key={q}>{q}</option>)}</select></Field>
            <Field label="ค้นหา"><input type="search" value={text} onChange={(e) => setText(e.target.value)} /></Field>
          </div>
          <Table rows={rows} rowKey={(x) => x.id}
            columns={[
              { head: 'ผู้ใช้', cell: (x) => <>{canOpen ? <Link to={`/settings/users/${x.userId}`}>{x.userName}</Link> : x.userName}<div className="muted">{x.employeeId}</div></> },
              { head: 'บทบาท', cell: (x) => <>{x.roleName}{!x.stillActive && <div><span className="tag">ถอนแล้ว</span></div>}</> },
              { head: 'ได้สิทธิ์เมื่อ', cell: (x) => (x.grantedAt ? formatDate(x.grantedAt) : '-') },
              { head: 'ใช้งานล่าสุด', cell: (x) => (x.lastSeenAt ? formatDateTime(x.lastSeenAt) : 'ไม่เคยเข้าใช้') },
              { head: 'ผลทบทวน', cell: (x) => {
                if (x.decision) return <><span className={`tag ${x.decision === 'KEEP' ? 'ok' : 'bad'}`}>{x.decision === 'KEEP' ? 'คงสิทธิ์' : 'ให้ถอนสิทธิ์'}</span><div className="muted">{x.reviewedBy}</div></>
                if (!can(me, 'access_review', 'UPDATE')) return <span className="tag warn">รอทบทวน</span>
                if (x.isSelf) return <span className="muted">ต้องให้ผู้ตรวจสอบคนอื่นทบทวน</span>
                return (
                  <div className="row-actions">
                    <button type="button" disabled={decide.isPending} aria-label={`คงสิทธิ์ ${x.roleName} ของ ${x.userName}`} onClick={() => decide.mutate({ id: x.id, decision: 'KEEP' })}>คงสิทธิ์</button>
                    <button type="button" className="danger" disabled={decide.isPending} aria-label={`ถอนสิทธิ์ ${x.roleName} ของ ${x.userName}`} onClick={() => decide.mutate({ id: x.id, decision: 'REVOKE' })}>ถอนสิทธิ์</button>
                  </div>
                )
              } },
            ]} />
        </>
      )}
    </>
  )
}
