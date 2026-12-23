import { Link } from 'react-router'
import { useMe } from '../../app/auth'
import { useFilter } from '../../components/Filters'
import { Empty, ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatDate } from '../../lib/format'
import { useProjects } from '../projects/useProjects'
import { useBaselines } from './useSchedule'

export function BaselineListPage() {
  const me = useMe()
  const list = useBaselines()
  const projects = useProjects()
  const { rows, filters } = useFilter(list.data, (b) => `${b.docNo} ${b.projectCode} ${b.projectName} ${b.reason}`)
  return (
    <>
      <PageHeader title="แผนทุกฉบับ" detail="แผนที่อนุมัติแล้วแก้ไม่ได้ การเลื่อนวันต้องขอปรับแผนเป็นฉบับใหม่"
        actions={(
          <>
            <Link className="button" to="/timeline">ดู Gantt</Link>
            {projects.data?.some((p) => p.pmId === me.id) && <Link className="button primary" to="new">สร้างหรือขอปรับแผน</Link>}
          </>
        )} />
      <ErrorNote error={list.error} />
      {list.isPending && <Loading />}
      {filters}
      {list.data && rows.length === 0 && <Empty>ไม่พบแผน</Empty>}
      {rows.length > 0 && (
        <div className="table-wrap">
          <table>
            <thead><tr><th>เลขที่</th><th>โครงการ</th><th>เหตุผล</th><th className="num">งาน</th><th>ช่วงแผน</th><th>วันส่งมอบ</th><th>สถานะ</th></tr></thead>
            <tbody>
              {rows.map((b) => (
                <tr key={b.id}>
                  <td><Link to={b.id}>{b.docNo}</Link><div className="muted">{b.createdBy}</div></td>
                  <td>{b.projectCode} {b.projectName}</td>
                  <td>{b.reason}</td>
                  <td className="num">{b.taskCount}</td>
                  <td>{b.plannedStart && b.plannedFinish && `${formatDate(b.plannedStart)} ถึง ${formatDate(b.plannedFinish)}`}</td>
                  <td>{b.deliveryDate ? formatDate(b.deliveryDate) : '-'}{b.affectsDelivery && <div><span className="tag bad">กระทบวันส่งมอบ</span></div>}</td>
                  <td><Status value={b.status} /></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  )
}
