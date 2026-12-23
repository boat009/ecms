import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { hasRole, isSiteStaff, useMe } from '../../app/auth'
import { ItemCell, Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatBaht, formatDate, formatQty } from '../../lib/format'
import { LOSS_KINDS } from './equipmentData'

export function LossListPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['equipment-losses'], queryFn: () => unwrap(api.GET('/api/v1/equipment-losses')) })
  return (
    <Register title="อุปกรณ์สูญหายและชำรุด" detail="เมื่ออนุมัติแล้ว มูลค่าลงเป็นต้นทุนของโครงการ"
      actions={
        <>
          <Link className="button" to="/equipment">ทะเบียนอุปกรณ์</Link>
          {(isSiteStaff(me) || hasRole(me, 'PM')) && <Link className="button primary" to="/equipment/losses/new">ทำรายงาน</Link>}
        </>
      }
      list={list} text={(l) => `${l.docNo} ${l.projectCode} ${l.projectName} ${l.itemCode} ${l.itemName} ${l.reason}`} empty="ยังไม่มีรายงาน"
      columns={[
        { head: 'เลขที่', cell: (l) => <><Link to={`/equipment/losses/${l.id}`}>{l.docNo}</Link><div className="muted">{LOSS_KINDS[l.kind]} พบ {formatDate(l.foundOn)}</div></> },
        { head: 'โครงการ', cell: (l) => l.projectCode },
        { head: 'อุปกรณ์', cell: (l) => <ItemCell name={l.itemName} code={l.itemCode} /> },
        { head: 'จำนวน', num: true, cell: (l) => `${formatQty(l.qty)} ${l.unit}` },
        !me.hidesCost && { head: 'มูลค่า (บาท)', num: true, cell: (l) => l.amount && formatBaht(l.amount) },
        { head: 'สถานะ', cell: (l) => <Status value={l.status} /> },
      ]} />
  )
}
