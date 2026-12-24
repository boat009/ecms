import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatBaht, formatDate, todayInBangkok } from '../../lib/format'
import { BILLING_KINDS } from './billingData'

export function BillingListPage() {
  const me = useMe()
  const today = todayInBangkok()
  const list = useQuery({ queryKey: ['ar-billings'], queryFn: () => unwrap(api.GET('/api/v1/ar-billings')) })
  return (
    <Register title="วางบิลและลูกหนี้" detail="PM และผู้จัดการบัญชีอนุมัติก่อนส่งให้ลูกค้า ระบบไม่ให้วางบิลเกินมูลค่าสัญญา"
      actions={
        <>
          <Link className="button" to="/billings/aging">อายุลูกหนี้</Link>
          {can(me, 'ar_billing', 'CREATE') && <Link className="button primary" to="/billings/new">วางบิล</Link>}
        </>
      }
      list={list} text={(b) => `${b.docNo} ${b.projectCode} ${b.projectName} ${b.clientName} ${b.description}`} empty="ยังไม่มีใบวางบิล"
      columns={[
        { head: 'เลขที่', cell: (b) => <><Link to={`/billings/${b.id}`}>{b.docNo}</Link><div className="muted">{BILLING_KINDS[b.kind]}</div></> },
        { head: 'ลูกค้า', cell: (b) => <>{b.clientName}<div className="muted">{b.projectCode}</div></> },
        { head: 'รายละเอียด', cell: (b) => b.description },
        { head: 'เรียกเก็บ (บาท)', num: true, cell: (b) => formatBaht(b.receivable) },
        { head: 'ค้างรับ (บาท)', num: true, cell: (b) => (['APPROVED', 'PARTIALLY_PAID', 'ETAX_ISSUED', 'ETAX_FAILED', 'PAID'].includes(b.status) ? formatBaht(b.outstanding) : '-') },
        { head: 'ครบกำหนด', cell: (b) => <>{formatDate(b.dueDate)}{b.dueDate < today && ['APPROVED', 'PARTIALLY_PAID', 'ETAX_ISSUED', 'ETAX_FAILED'].includes(b.status) && <div className="over">เกินกำหนด</div>}</> },
        { head: 'สถานะ', cell: (b) => <Status value={b.status} /> },
      ]} />
  )
}
