import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatBaht, formatDate } from '../../lib/format'

export function HQRequisitionListPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['hq-requisitions'], queryFn: () => unwrap(api.GET('/api/v1/hq-requisitions')) })
  return (
    <Register title="ใบขอซื้อเติมคลัง HQ" detail="ระบบร่างใบให้เองเมื่อของพร้อมจ่ายต่ำกว่าจุดสั่งซื้อ"
      actions={can(me, 'hq_pr', 'CREATE') && <Link className="button primary" to="/hq-requisitions/new">สร้างใบขอซื้อเติมคลัง</Link>}
      list={list} text={(r) => `${r.docNo} ${r.purpose} ${r.createdBy}`} empty="ยังไม่มีใบขอซื้อเติมคลัง"
      columns={[
        { head: 'เลขที่', cell: (r) => <><Link to={`/hq-requisitions/${r.id}`}>{r.docNo}</Link><div className="muted">{r.purpose}</div></> },
        { head: 'ต้องการใช้', cell: (r) => formatDate(r.neededBy) },
        { head: 'ผู้ขอ', cell: (r) => (r.bySystem ? 'ระบบ (ถึงจุดสั่งซื้อ)' : r.createdBy) },
        !me.hidesCost && { head: 'ยอด (บาท)', num: true, cell: (r) => r.total && formatBaht(r.total) },
        { head: 'สถานะ', cell: (r) => <><Status value={r.status} /> {r.overBudget && <span className="tag bad">เกินงบ</span>}</> },
      ]} />
  )
}
