import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Register, Table } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatBaht, formatDate, todayInBangkok } from '../../lib/format'
import { orderNo, useOrderable } from './orderData'

export function OrderListPage() {
  const me = useMe()
  const buyer = can(me, 'po', 'CREATE')
  const list = useQuery({ queryKey: ['orders'], queryFn: () => unwrap(api.GET('/api/v1/purchase-orders')) })
  const waiting = useOrderable(buyer)
  const today = todayInBangkok()
  return (
    <Register title="ใบสั่งซื้อ" detail="แสดง 300 ใบล่าสุด" list={list} text={(o) => `${o.docNo} ${o.prDocNo} ${o.vendorName} ${o.projectCode ?? 'HQ'}`} empty="ยังไม่มีใบสั่งซื้อ"
      columns={[
        { head: 'เลขที่', cell: (o) => <><Link to={`/purchase-orders/${o.id}`}>{orderNo(o)}</Link><div className="muted">จาก {o.prDocNo}</div></> },
        { head: 'คู่ค้า', cell: (o) => <>{o.vendorName}{o.singleSource && <div className="muted">ไม่มีคู่เทียบ</div>}</> },
        { head: 'ส่งที่', cell: (o) => o.projectCode ?? 'คลัง HQ' },
        {
          head: 'กำหนดส่ง',
          cell: (o) => <>{formatDate(o.deliveryDate)}{o.deliveryDate < today && (o.status === 'APPROVED' || o.status === 'PARTIALLY_RECEIVED') && <div className="over">เลยกำหนด</div>}</>,
        },
        !me.hidesCost && { head: 'ยอด (บาท)', num: true, cell: (o) => o.total && formatBaht(o.total) },
        { head: 'สถานะ', cell: (o) => <Status value={o.status} /> },
      ]}>
      {!!waiting.data?.length && (
        <section className="card">
          <h2>ใบขอซื้อรอออก PO ({waiting.data.length})</h2>
          <Table rows={waiting.data} rowKey={(r) => r.prId}
            columns={[
              { head: 'ใบขอซื้อ', cell: (r) => <>{r.docNo}<div className="muted">{r.purpose}</div></> },
              { head: 'ส่งที่', cell: (r) => r.projectCode ?? 'คลัง HQ' },
              { head: 'รายการที่เหลือ', cell: (r) => r.lines.length },
              { head: 'ต้องการใช้', cell: (r) => <span className={r.neededBy < today ? 'over' : ''}>{formatDate(r.neededBy)}</span> },
              { head: 'ดำเนินการ', cell: (r) => <Link className="button" to={`/purchase-orders/new?pr=${r.prId}`}>ออกใบสั่งซื้อ</Link> },
            ]} />
        </section>
      )}
    </Register>
  )
}
