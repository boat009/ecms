import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { useFilter } from '../../components/Filters'
import { Empty, ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht } from '../../lib/format'

export function BoqListPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['boqs'], queryFn: () => unwrap(api.GET('/api/v1/boqs')) })
  const { rows, filters } = useFilter(list.data, (b) => `${b.docNo} ${b.projectCode} ${b.projectName}`)
  return (
    <>
      <PageHeader title="BOQ และ Control Budget" detail="เมื่ออนุมัติ ระบบล็อก BOQ และตั้งงบต่อ WBS ให้โครงการ"
        actions={can(me, 'boq', 'CREATE') && <Link className="button primary" to="/boq/new">สร้าง BOQ</Link>} />
      <ErrorNote error={list.error} />
      {list.isPending && <Loading />}
      {filters}
      {list.data && rows.length === 0 && <Empty>ไม่พบ BOQ</Empty>}
      {rows.length > 0 && (
        <div className="table-wrap">
          <table>
            <thead><tr><th>เลขที่</th><th>โครงการ</th><th className="num">บรรทัด</th><th className="num">ราคาเสนอขาย (บาท)</th><th className="num">Control Budget (บาท)</th><th>สถานะ</th></tr></thead>
            <tbody>
              {rows.map((b) => (
                <tr key={b.id}>
                  <td><Link to={`/boq/${b.id}`}>{b.docNo}</Link><div className="muted">{b.createdBy}</div></td>
                  <td>{b.projectCode} {b.projectName}</td>
                  <td className="num">{b.lineCount}</td>
                  <td className="num">{formatBaht(b.sellingTotal)}</td>
                  <td className="num">{formatBaht(b.controlTotal)}</td>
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
