import { Link } from 'react-router'
import { can, useMe } from '../../app/auth'
import { Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatBaht, formatDate, todayInBangkok } from '../../lib/format'
import { INVOICE_SOURCES, isPayable, useInvoices } from './payableData'

export function PayableListPage() {
  const me = useMe()
  const list = useInvoices()
  const today = todayInBangkok()
  const late = list.data?.filter((i) => isPayable(i) && Number(i.open) > 0 && i.dueDate < today).length ?? 0
  const creator = can(me, 'ap_payment', 'CREATE')
  return (
    <Register title="เจ้าหนี้และใบแจ้งหนี้" detail="ระบบเทียบใบแจ้งหนี้กับ PO และใบรับของ ถ้าต่างเกินเกณฑ์จะพักจ่ายจนกว่าผู้จัดการบัญชีปลดล็อก"
      actions={creator && <><Link className="button" to="/payments/new">ทำใบสั่งจ่าย</Link><Link className="button primary" to="/payables/new">บันทึกใบแจ้งหนี้</Link></>}
      list={list} text={(i) => `${i.invoiceNo} ${i.vendorName} ${i.sourceDocNo} ${i.projectCode ?? ''}`} empty="ยังไม่มีใบแจ้งหนี้"
      columns={[
        { head: 'ใบแจ้งหนี้', cell: (i) => <><Link to={`/payables/${i.id}`}>{i.invoiceNo}</Link><div className="muted">{INVOICE_SOURCES[i.source]}{i.source === 'PO' && ` ${i.sourceDocNo}`}</div></> },
        { head: 'คู่ค้า', cell: (i) => <>{i.vendorName}{i.vendorOnHold && <div className="over">พักจ่ายเงินคู่ค้า</div>}</> },
        { head: 'โครงการ', cell: (i) => i.projectCode ?? 'คลัง HQ' },
        { head: 'ยอดสุทธิ (บาท)', num: true, cell: (i) => formatBaht(i.payable) },
        { head: 'ยังไม่ทำจ่าย (บาท)', num: true, cell: (i) => (i.status === 'CANCELLED' ? '-' : formatBaht(i.open)) },
        { head: 'ครบกำหนด', cell: (i) => <>{formatDate(i.dueDate)}{i.dueDate < today && Number(i.open) > 0 && i.status !== 'CANCELLED' && <div className="over">เกินกำหนด</div>}</> },
        { head: 'สถานะ', cell: (i) => <Status value={i.status} /> },
      ]}>
      {late > 0 && <p className="note warn">มีใบแจ้งหนี้ที่พร้อมจ่ายแต่เกินกำหนดแล้ว {late} ใบ</p>}
    </Register>
  )
}
