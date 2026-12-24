import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { hasRole, isSiteStaff, useMe } from '../../app/auth'
import { Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatBaht, formatDate } from '../../lib/format'
import { TRANSFER_KINDS } from './transferData'

export function TransferListPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['transfers'], queryFn: () => unwrap(api.GET('/api/v1/transfers')) })
  return (
    <Register title="โอนย้ายและส่งคืน" detail="ของที่ส่งแล้วอยู่ในคลังระหว่างทางจนกว่าปลายทางจะตรวจรับ"
      actions={
        <>
          <Link className="button" to="/transfers/in-transit">ของระหว่างทาง</Link>
          {(isSiteStaff(me) || hasRole(me, 'PM')) && <Link className="button primary" to="/transfers/new">สร้างใบโอน</Link>}
        </>
      }
      list={list} text={(t) => `${t.docNo} ${t.mrDocNo ?? ''} ${t.fromName} ${t.toName} ${t.reason}`} empty="ยังไม่มีการโอนย้าย"
      columns={[
        { head: 'เลขที่', cell: (t) => <><Link to={`/transfers/${t.id}`}>{t.docNo}</Link><div className="muted">{TRANSFER_KINDS[t.kind]}{t.mrDocNo && ` จาก ${t.mrDocNo}`}</div></> },
        { head: 'ต้นทาง', cell: (t) => t.fromName },
        { head: 'ปลายทาง', cell: (t) => t.toName },
        { head: 'ส่งเมื่อ', cell: (t) => (t.shippedAt ? formatDate(t.shippedAt) : '-') },
        !me.hidesCost && { head: 'มูลค่า (บาท)', num: true, cell: (t) => (t.value ? formatBaht(t.value) : '-') },
        { head: 'สถานะ', cell: (t) => <Status value={t.status} /> },
      ]} />
  )
}
