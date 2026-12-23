import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Register, Table } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatDate, todayInBangkok } from '../../lib/format'
import { useReceivable } from './receiptData'

export function ReceiptListPage() {
  const me = useMe()
  const receiver = can(me, 'gr', 'CREATE')
  const list = useQuery({ queryKey: ['receipts'], queryFn: () => unwrap(api.GET('/api/v1/goods-receipts')) })
  const waiting = useReceivable('RECEIPT', receiver)
  const today = todayInBangkok()
  return (
    <Register title="ตรวจรับของ" detail="แสดง 300 ใบล่าสุด"
      actions={receiver && <Link className="button" to="/goods-receipts/new?kind=VENDOR_RETURN">คืนของให้ผู้ขาย</Link>}
      list={list} text={(r) => `${r.docNo} ${r.poDocNo} ${r.vendorName} ${r.deliveryNoteNo}`} empty="ยังไม่มีใบรับของ"
      columns={[
        { head: 'เลขที่', cell: (r) => <><Link to={`/goods-receipts/${r.id}`}>{r.docNo}</Link><div className="muted">{r.kind === 'RECEIPT' ? 'รับของ' : 'คืนผู้ขาย'}</div></> },
        { head: 'ใบสั่งซื้อ', cell: (r) => <>{r.poDocNo}<div className="muted">{r.vendorName}</div></> },
        { head: 'ใบส่งของ', cell: (r) => r.deliveryNoteNo },
        { head: 'คลัง', cell: (r) => r.warehouseName },
        { head: 'วันที่', cell: (r) => formatDate(r.documentDate) },
        { head: 'ผู้รับ', cell: (r) => <>{r.receivedBy}{r.substitute && <div className="muted">รับแทน</div>}</> },
        { head: 'สถานะ', cell: (r) => <Status value={r.status} /> },
      ]}>
      {!!waiting.data?.length && (
        <section className="card">
          <h2>ใบสั่งซื้อที่รอรับของ ({waiting.data.length})</h2>
          <Table rows={waiting.data} rowKey={(o) => o.poId}
            columns={[
              { head: 'ใบสั่งซื้อ', cell: (o) => <>{o.docNo}<div className="muted">{o.vendorName}</div></> },
              { head: 'ส่งที่', cell: (o) => o.warehouseName },
              { head: 'กำหนดส่ง', cell: (o) => <span className={o.deliveryDate < today ? 'over' : ''}>{formatDate(o.deliveryDate)}</span> },
              { head: 'สถานะ', cell: (o) => <Status value={o.status} /> },
              { head: 'ดำเนินการ', cell: (o) => (o.blocked ? <span className="muted">คุณเกี่ยวข้องกับการสั่งซื้อใบนี้ ต้องให้ผู้อื่นรับ</span> : <Link className="button" to={`/goods-receipts/new?po=${o.poId}`}>รับของ</Link>) },
            ]} />
        </section>
      )}
    </Register>
  )
}
