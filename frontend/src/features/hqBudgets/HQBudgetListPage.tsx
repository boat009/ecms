import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatBaht } from '../../lib/format'

export function HQBudgetListPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['hq-budgets'], queryFn: () => unwrap(api.GET('/api/v1/hq-budgets')) })
  return (
    <Register title="งบคลังกลาง" detail="วงเงินซื้อของเข้าคลัง HQ ต่อปี ใบขอซื้อเติมคลังตัดงบนี้ตั้งแต่ส่งอนุมัติ"
      actions={can(me, 'hq_budget', 'CREATE') && <Link className="button primary" to="/hq-budgets/new">เสนองบปีใหม่</Link>}
      list={list} text={(b) => String(b.year)} empty="ยังไม่มีงบคลังกลาง"
      columns={[
        { head: 'ปี', cell: (b) => <Link to={`/hq-budgets/${b.id}`}>{b.year + 543}</Link> },
        { head: 'วงเงิน (บาท)', num: true, cell: (b) => formatBaht(b.amount) },
        { head: 'ใช้ไปแล้ว', num: true, cell: (b) => formatBaht(b.consumed) },
        { head: 'คงเหลือ', num: true, cell: (b) => <span className={b.remaining.startsWith('-') ? 'over strong' : 'strong'}>{formatBaht(b.remaining)}</span> },
        { head: 'ผู้เสนอ', cell: (b) => b.createdBy },
        { head: 'สถานะ', cell: (b) => <Status value={b.status} /> },
      ]} />
  )
}
