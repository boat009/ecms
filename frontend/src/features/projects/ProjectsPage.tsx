import { useQuery } from '@tanstack/react-query'
import { api, unwrap, type Schemas } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Empty, ErrorNote, Loading, PageHeader } from '../../components/ui'
import { formatBaht } from '../../lib/format'

export function ProjectsPage() {
  const me = useMe()
  const projects = useQuery({ queryKey: ['projects'], queryFn: () => unwrap(api.GET('/api/v1/projects')) })
  const showBudget = !me.hidesCost && can(me, 'boq', 'READ')
  return (
    <>
      <PageHeader title="โครงการและงบประมาณ" detail={showBudget && 'คงเหลือ = Control Budget − (Committed + Uninstalled + Actual)'} />
      <ErrorNote error={projects.error} />
      {projects.isPending && <Loading />}
      {projects.data?.length === 0 && <Empty>คุณยังไม่ได้รับมอบหมายโครงการ</Empty>}
      {projects.data?.map((p) => (
        <section className="card" key={p.id}>
          <h2>{p.code} {p.name}</h2>
          <p className="muted">PM: {p.pm ?? 'ยังไม่มอบหมาย'}</p>
          {showBudget && <BudgetTable project={p} />}
        </section>
      ))}
    </>
  )
}

function BudgetTable({ project }: { project: Schemas['Project'] }) {
  const budgets = useQuery({
    queryKey: ['budgets', project.id],
    queryFn: () => unwrap(api.GET('/api/v1/projects/{id}/budgets', { params: { path: { id: project.id } } })),
  })
  if (budgets.error) return <ErrorNote error={budgets.error} />
  if (!budgets.data) return <Loading />
  return (
    <div className="table-wrap">
      <table>
        <thead>
          <tr><th>WBS</th><th className="num">Control Budget</th><th className="num">Committed</th><th className="num">Uninstalled</th><th className="num">Actual</th><th className="num">คงเหลือ</th></tr>
        </thead>
        <tbody>
          {budgets.data.map((b) => (
            <tr key={b.wbsCode}>
              <td>{b.wbsCode} {b.wbsName}</td>
              {[b.control, b.committed, b.uninstalled, b.actual].map((v, i) => <td key={i} className="num">{formatBaht(v)}</td>)}
              <td className={`num strong ${b.remaining.startsWith('-') ? 'over' : ''}`}>{formatBaht(b.remaining)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}
