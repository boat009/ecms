import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatBaht, formatDate } from '../../lib/format'

const side = (s: Schemas['BudgetTransferSide']) => <>{s.projectCode}<div className="muted">{s.wbsCode} {s.wbsName}</div></>

export function BudgetTransferListPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['budget-transfers'], queryFn: () => unwrap(api.GET('/api/v1/budget-transfers')) })
  return (
    <Register title="โอนงบ" detail="ย้าย Control Budget ระหว่าง WBS หรือระหว่างโครงการ งบรวมไม่เปลี่ยน"
      actions={can(me, 'budget_transfer', 'CREATE') && <Link className="button primary" to="/budget-transfers/new">โอนงบ</Link>}
      list={list} text={(t) => `${t.docNo} ${t.from.projectCode} ${t.from.wbsCode} ${t.to.projectCode} ${t.to.wbsCode} ${t.reason}`} empty="ยังไม่มีการโอนงบ"
      columns={[
        { head: 'เลขที่', cell: (t) => <><Link to={`/budget-transfers/${t.id}`}>{t.docNo}</Link><div className="muted">{formatDate(t.createdAt)}</div></> },
        { head: 'จาก', cell: (t) => side(t.from) },
        { head: 'ไป', cell: (t) => side(t.to) },
        { head: 'จำนวน (บาท)', num: true, cell: (t) => formatBaht(t.amount) },
        { head: 'เหตุผล', cell: (t) => t.reason },
        { head: 'สถานะ', cell: (t) => <Status value={t.status} /> },
      ]} />
  )
}
