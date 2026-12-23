import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { ItemCell, Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatBaht, formatDate } from '../../lib/format'

export function RentalRateListPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['rental-rates'], queryFn: () => unwrap(api.GET('/api/v1/rental-rates')) })
  return (
    <Register title="อัตราค่าเช่าอุปกรณ์" detail="ค่าเสื่อมบวกค่าบำรุงรักษาต่อหน่วยต่อวัน MD อนุมัติ"
      actions={
        <>
          <Link className="button" to="/equipment">ทะเบียนอุปกรณ์</Link>
          {can(me, 'rental_rate', 'CREATE') && <Link className="button primary" to="/equipment/rates/new">เสนออัตรา</Link>}
        </>
      }
      list={list} text={(r) => `${r.docNo} ${r.itemCode} ${r.itemName}`} empty="ยังไม่มีอัตราค่าเช่า"
      columns={[
        { head: 'เลขที่', cell: (r) => <Link to={`/equipment/rates/${r.id}`}>{r.docNo}</Link> },
        { head: 'อุปกรณ์', cell: (r) => <ItemCell name={r.itemName} code={r.itemCode} /> },
        { head: 'ใช้ตั้งแต่', cell: (r) => formatDate(r.effectiveFrom) },
        { head: 'ต่อวัน (บาท)', num: true, cell: (r) => `${formatBaht(r.ratePerDay)} ต่อ${r.unit}` },
        { head: 'สถานะ', cell: (r) => <Status value={r.status} /> },
      ]} />
  )
}
