import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatBaht, formatDate } from '../../lib/format'

export function PaymentListPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['ap-payments'], queryFn: () => unwrap(api.GET('/api/v1/ap-payments')) })
  return (
    <Register title="ใบสั่งจ่าย" detail="รวมใบแจ้งหนี้ของคู่ค้ารายเดียวไว้ในใบเดียวได้ อนุมัติตามวงเงิน TOA #11"
      actions={can(me, 'ap_payment', 'CREATE') && <Link className="button primary" to="/payments/new">ทำใบสั่งจ่าย</Link>}
      list={list} text={(p) => `${p.docNo} ${p.vendorName} ${p.note}`} empty="ยังไม่มีใบสั่งจ่าย"
      columns={[
        { head: 'เลขที่', cell: (p) => <Link to={`/payments/${p.id}`}>{p.docNo}</Link> },
        { head: 'คู่ค้า', cell: (p) => p.vendorName },
        { head: 'ใบแจ้งหนี้', num: true, cell: (p) => `${p.invoices} ใบ` },
        { head: 'ยอดจ่าย (บาท)', num: true, cell: (p) => formatBaht(p.amount) },
        { head: 'วันที่จ่าย', cell: (p) => formatDate(p.payOn) },
        { head: 'ผู้จัดทำ', cell: (p) => p.createdBy },
        { head: 'สถานะ', cell: (p) => <Status value={p.status} /> },
      ]} />
  )
}
