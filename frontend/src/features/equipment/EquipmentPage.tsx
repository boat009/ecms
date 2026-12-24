import { Link } from 'react-router'
import type { Schemas } from '../../api/client'
import { can, hasRole, isSiteStaff, useMe } from '../../app/auth'
import { ItemCell, Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatBaht, formatDate, formatQty, todayInBangkok } from '../../lib/format'
import { useHoldings } from './equipmentData'

const overdue = (h: Schemas['EquipmentHolding']) => h.status === 'ON_SITE' && h.plannedReturnOn !== null && h.plannedReturnOn < todayInBangkok()

/** ทะเบียนอุปกรณ์ที่แต่ละไซต์ถืออยู่ */
export function EquipmentPage() {
  const me = useMe()
  const list = useHoldings()
  const site = isSiteStaff(me) || hasRole(me, 'PM')
  const late = list.data?.filter(overdue).length ?? 0
  return (
    <Register title="อุปกรณ์หมุนเวียน" detail="ค่าเช่าคิดทุกวันตั้งแต่วันที่ไซต์รับจนถึงวันที่คลัง HQ รับคืน แล้วลงต้นทุนของ WBS"
      actions={
        <>
          <Link className="button" to="/equipment/transfers">ใบยืมและใบคืน</Link>
          <Link className="button" to="/equipment/losses">สูญหายและชำรุด</Link>
          {can(me, 'rental_rate', 'READ') && <Link className="button" to="/equipment/rates">อัตราค่าเช่า</Link>}
          {site && <Link className="button" to="/equipment/transfers/new?kind=SITE_TO_HQ">ส่งคืน</Link>}
          {site && <Link className="button primary" to="/equipment/transfers/new">ขอยืม</Link>}
        </>
      }
      list={list} text={(h) => `${h.itemCode} ${h.itemName} ${h.projectCode} ${h.projectName} ${h.wbsCode} ${h.outDocNo}`} empty="ยังไม่มีอุปกรณ์อยู่ที่ไซต์"
      columns={[
        { head: 'อุปกรณ์', cell: (h) => <ItemCell name={h.itemName} code={h.itemCode} note={<Link to={`/equipment/transfers/${h.outTransferId}`}>{h.outDocNo}</Link>} /> },
        { head: 'โครงการ', cell: (h) => <>{h.projectCode}<div className="muted">{h.wbsCode}</div></> },
        { head: 'จำนวน', num: true, cell: (h) => `${formatQty(h.qty)} ${h.unit}` },
        { head: 'อยู่ไซต์ตั้งแต่', cell: (h) => formatDate(h.onSiteFrom) },
        { head: 'กำหนดคืน', cell: (h) => h.plannedReturnOn && <>{formatDate(h.plannedReturnOn)}{overdue(h) && <div className="over">เกินกำหนด</div>}</> },
        !me.hidesCost && { head: 'ค่าเช่าต่อวัน (บาท)', num: true, cell: (h) => (h.ratePerDay ? `${formatBaht(h.ratePerDay)} ต่อ${h.unit}` : '-') },
        !me.hidesCost && { head: 'ค่าเช่าสะสม (บาท)', num: true, cell: (h) => h.rent && formatBaht(h.rent) },
        { head: 'สถานะ', cell: (h) => <Status value={h.status} /> },
      ]}>
      {late > 0 && <p className="note warn">มีอุปกรณ์เกินกำหนดคืน {late} รายการ ค่าเช่ายังเดินต่อทุกวัน</p>}
    </Register>
  )
}
