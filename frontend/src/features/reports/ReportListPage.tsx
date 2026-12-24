import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { useFilter } from '../../components/Filters'
import { Empty, ErrorNote, Field, Loading, PageHeader, Status } from '../../components/ui'
import { dayNumber, dayToDate } from '../../lib/dates'
import { formatDate, todayInBangkok } from '../../lib/format'
import { SyncTags } from '../../components/SyncTags'

export function ReportListPage() {
  const [from, setFrom] = useState(() => dayToDate(dayNumber(todayInBangkok()) - 30))
  const [to, setTo] = useState(todayInBangkok)
  const list = useQuery({
    queryKey: ['daily-reports', from, to],
    queryFn: () => unwrap(api.GET('/api/v1/daily-reports', { params: { query: { ...(from && { from }), ...(to && { to }) } } })),
    placeholderData: keepPreviousData,
  })
  const { rows, filters } = useFilter(list.data, (r) => `${r.docNo} ${r.projectCode} ${r.projectName} ${r.createdBy}`)
  return (
    <>
      <PageHeader title="รายงานประจำวัน" detail="หน้างานบันทึกในแอปมือถือ PM อนุมัติแล้วความคืบหน้าจึงเข้าแผน รายงานที่ยังไม่จบแสดงเสมอ" />
      <div className="filters">
        <Field label="ตั้งแต่วันที่"><input type="date" value={from} max={to} onChange={(e) => setFrom(e.target.value)} /></Field>
        <Field label="ถึงวันที่"><input type="date" value={to} min={from} onChange={(e) => setTo(e.target.value)} /></Field>
      </div>
      <ErrorNote error={list.error} />
      {list.isPending && <Loading />}
      {filters}
      {list.data && rows.length === 0 && <Empty>ไม่พบรายงานในช่วงนี้</Empty>}
      {rows.length > 0 && (
        <div className="table-wrap">
          <table>
            <thead><tr><th>วันที่</th><th>โครงการ</th><th>ผู้รายงาน</th><th className="num">งาน</th><th className="num">รูป</th><th>สถานะ</th></tr></thead>
            <tbody>
              {rows.map((r) => (
                <tr key={r.id}>
                  <td><Link to={r.id}>{formatDate(r.reportDate)}</Link><div className="muted">{r.docNo}</div></td>
                  <td>{r.projectCode} {r.projectName}</td>
                  <td>{r.createdBy}</td>
                  <td className="num">{r.taskCount}</td>
                  <td className="num">{r.photoCount}</td>
                  <td><Status value={r.status} /> <SyncTags {...r} /></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  )
}
