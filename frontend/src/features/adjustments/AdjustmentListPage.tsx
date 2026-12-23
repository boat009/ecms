import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, hasRole, isSiteStaff, useMe } from '../../app/auth'
import { ItemCell, Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatBaht, formatDate, formatQty } from '../../lib/format'
import { ADJUSTMENT_KINDS } from './adjustmentData'

export function AdjustmentListPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['adjustments'], queryFn: () => unwrap(api.GET('/api/v1/stock-adjustments')) })
  return (
    <Register title="ของสูญหายและค่าเผื่อ" detail="ยอดในคลังและบัญชีเปลี่ยนเมื่ออนุมัติครบแล้วเท่านั้น"
      actions={
        <>
          {can(me, 'stock_valuation', 'CREATE') && <Link className="button primary" to="/stock-adjustments/new?kind=WRITE_DOWN">ตั้งหรือกลับค่าเผื่อ</Link>}
          {(isSiteStaff(me) || hasRole(me, 'WAREHOUSE_OFFICER')) && <Link className="button primary" to="/stock-adjustments/new?kind=WRITE_OFF">ทำใบตัดสูญหาย</Link>}
        </>
      }
      list={list} text={(a) => `${a.docNo} ${a.itemCode} ${a.itemName} ${a.warehouseName} ${a.reason}`} empty="ยังไม่มีรายการ"
      columns={[
        { head: 'เลขที่', cell: (a) => <><Link to={`/stock-adjustments/${a.id}`}>{a.docNo}</Link><div className="muted">{ADJUSTMENT_KINDS[a.kind]}</div></> },
        { head: 'สินค้า', cell: (a) => <ItemCell name={a.itemName} code={a.itemCode} note={a.warehouseName} /> },
        { head: 'จำนวน', num: true, cell: (a) => (Number(a.qty) > 0 ? `${formatQty(a.qty)} ${a.unit}` : '-') },
        !me.hidesCost && { head: 'มูลค่า (บาท)', num: true, cell: (a) => a.amount && formatBaht(a.amount) },
        { head: 'วันที่', cell: (a) => formatDate(a.documentDate) },
        { head: 'สถานะ', cell: (a) => <Status value={a.status} /> },
      ]} />
  )
}
