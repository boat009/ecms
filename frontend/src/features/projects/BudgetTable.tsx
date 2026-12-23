import { useQuery } from '@tanstack/react-query'
import { api, unwrap } from '../../api/client'
import { Empty, ErrorNote, Loading } from '../../components/ui'
import { formatBaht } from '../../lib/format'

export function BudgetTable({ projectId }: { projectId: string }) {
  const budgets = useQuery({
    queryKey: ['budgets', projectId],
    queryFn: () => unwrap(api.GET('/api/v1/projects/{id}/budgets', { params: { path: { id: projectId } } })),
  })
  if (budgets.error) return <ErrorNote error={budgets.error} />
  if (!budgets.data) return <Loading />
  if (budgets.data.length === 0) return <Empty>ยังไม่มีงบ งบจะเกิดขึ้นเมื่อ BOQ ได้รับอนุมัติ</Empty>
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
