import { Link, useParams } from 'react-router'
import { can, useMe } from '../../app/auth'
import { ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatDate } from '../../lib/format'
import { AssignPanel } from './AssignPanel'
import { BudgetTable } from './BudgetTable'
import { TeamPanel } from './TeamPanel'
import { useProject } from './useProjects'

export function ProjectPage() {
  const { id = '' } = useParams()
  const me = useMe()
  const { data: project, error } = useProject(id)
  if (error) return <ErrorNote error={error} />
  if (!project) return <Loading />
  const canUpdate = can(me, 'project', 'UPDATE') && project.status !== 'CLOSED'
  return (
    <>
      <PageHeader title={`${project.code} ${project.name}`} detail={<Status value={project.status} />} actions={(
        <>
          {can(me, 'timeline', 'READ') && <Link className="button" to={`/timeline?q=${encodeURIComponent(project.code)}`}>ดูแผนงาน</Link>}
          {canUpdate && <Link className="button" to="edit">แก้ไข</Link>}
        </>
      )} />
      <section className="card">
        <dl>
          <div><dt>ลูกค้า</dt><dd>{project.clientName}</dd></div>
          <div><dt>PM</dt><dd>{project.pm ?? 'ยังไม่มอบหมาย'}</dd></div>
          <div><dt>Senior PM</dt><dd>{project.seniorPm ?? '-'}</dd></div>
          <div><dt>ระยะเวลา</dt><dd>{project.startDate && project.endDate ? `${formatDate(project.startDate)} ถึง ${formatDate(project.endDate)}` : '-'}</dd></div>
        </dl>
      </section>
      {canUpdate && <AssignPanel project={project} />}
      {!me.hidesCost && can(me, 'boq', 'READ') && (
        <section className="card">
          <h2>งบประมาณต่อ WBS (บาท)</h2>
          <p className="muted">คงเหลือ = Control Budget − (Committed + Uninstalled + Actual)</p>
          <BudgetTable projectId={project.id} />
        </section>
      )}
      <TeamPanel projectId={project.id} />
    </>
  )
}
