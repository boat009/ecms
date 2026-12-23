import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Empty, ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht, formatDate } from '../../lib/format'

export function RequisitionListPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['requisitions'], queryFn: () => unwrap(api.GET('/api/v1/purchase-requisitions')) })
  return (
    <>
      <PageHeader title="ใบขอซื้อหน้างาน" detail="แสดง 200 ใบล่าสุดของโครงการที่คุณดูแล"
        actions={can(me, 'site_pr', 'CREATE') && <Link className="button primary" to="/requisitions/new">สร้างใบขอซื้อ</Link>} />
      <ErrorNote error={list.error} />
      {list.isPending && <Loading />}
      {list.data?.length === 0 && <Empty>ยังไม่มีใบขอซื้อ</Empty>}
      {!!list.data?.length && (
        <div className="table-wrap">
          <table>
            <thead>
              <tr><th>เลขที่</th><th>โครงการ</th><th>WBS</th><th>ต้องการใช้</th>{!me.hidesCost && <th className="num">ยอด (บาท)</th>}<th>สถานะ</th></tr>
            </thead>
            <tbody>
              {list.data.map((r) => (
                <tr key={r.id}>
                  <td><Link to={`/requisitions/${r.id}`}>{r.docNo}</Link><div className="muted">{r.purpose}</div></td>
                  <td>{r.projectCode}</td>
                  <td>{r.wbsCode} {r.wbsName}</td>
                  <td>{formatDate(r.neededBy)}</td>
                  {!me.hidesCost && <td className="num">{r.total && formatBaht(r.total)}</td>}
                  <td><Status value={r.status} /> {r.overBudget && <span className="tag bad">เกินงบ</span>}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  )
}
