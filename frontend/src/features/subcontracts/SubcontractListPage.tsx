import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatBaht } from '../../lib/format'
import { contractNo } from './subcontractData'

export function SubcontractListPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['subcontracts'], queryFn: () => unwrap(api.GET('/api/v1/subcontracts')) })
  return (
    <Register title="สัญญาผู้รับเหมาช่วง" detail={can(me, 'subcon_contract', 'READ') ? 'สัญญาที่อนุมัติแล้วผูกพันงบของแต่ละ WBS จนกว่าจะเบิกงวดครบหรือปิดยอด' : 'แสดงเฉพาะสัญญาที่คุณจัดทำ'}
      actions={can(me, 'subcon_contract', 'CREATE') && <Link className="button primary" to="/subcontracts/new">ทำสัญญา</Link>}
      list={list} text={(c) => `${c.docNo} ${c.projectCode} ${c.projectName} ${c.vendorName} ${c.scope}`} empty="ยังไม่มีสัญญาผู้รับเหมาช่วง"
      columns={[
        { head: 'เลขที่', cell: (c) => <><Link to={`/subcontracts/${c.id}`}>{contractNo(c)}</Link><div className="muted">{c.scope}</div></> },
        { head: 'ผู้รับเหมา', cell: (c) => c.vendorName },
        { head: 'โครงการ', cell: (c) => c.projectCode },
        { head: 'มูลค่า (บาท)', num: true, cell: (c) => formatBaht(c.total) },
        { head: 'เบิกแล้ว (บาท)', num: true, cell: (c) => formatBaht(c.certified) },
        { head: 'สถานะ', cell: (c) => <><Status value={c.status} /> {c.overBudget && <span className="tag bad">เกินงบ</span>}</> },
      ]} />
  )
}
