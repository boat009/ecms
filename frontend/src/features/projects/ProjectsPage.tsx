import { Link } from 'react-router'
import { can, useMe } from '../../app/auth'
import { useFilter } from '../../components/Filters'
import { Empty, ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatDate } from '../../lib/format'
import { useProjects } from './useProjects'

export function ProjectsPage() {
  const me = useMe()
  const projects = useProjects()
  const { rows, filters } = useFilter(projects.data, (p) => `${p.code} ${p.name} ${p.clientName} ${p.pm ?? ''}`)
  return (
    <>
      <PageHeader title="โครงการและงบประมาณ" detail="เปิดโครงการเพื่อดูงบต่อ WBS และทีมหน้างาน"
        actions={can(me, 'project', 'CREATE') && <Link className="button primary" to="/projects/new">เปิดโครงการ</Link>} />
      <ErrorNote error={projects.error} />
      {projects.isPending && <Loading />}
      {projects.data?.length === 0 && <Empty>คุณยังไม่ได้รับมอบหมายโครงการ</Empty>}
      {filters}
      {rows.length > 0 && (
        <div className="table-wrap">
          <table>
            <thead><tr><th>รหัส</th><th>โครงการ</th><th>PM</th><th>ระยะเวลา</th><th>สถานะ</th></tr></thead>
            <tbody>
              {rows.map((p) => (
                <tr key={p.id}>
                  <td><Link to={`/projects/${p.id}`}>{p.code}</Link></td>
                  <td>{p.name}<div className="muted">{p.clientName}</div></td>
                  <td>{p.pm ?? 'ยังไม่มอบหมาย'}</td>
                  <td>{p.startDate && p.endDate ? `${formatDate(p.startDate)} ถึง ${formatDate(p.endDate)}` : '-'}</td>
                  <td><Status value={p.status} /></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  )
}
