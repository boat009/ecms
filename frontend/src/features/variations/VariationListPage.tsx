import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatBaht } from '../../lib/format'
import { VARIATION_KINDS } from './variationData'

export function VariationListPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['variations'], queryFn: () => unwrap(api.GET('/api/v1/variation-orders')) })
  return (
    <Register title="งานเพิ่ม-ลด (VO)" detail={can(me, 'vo', 'READ') ? 'งบ มูลค่าสัญญา และวันส่งมอบปรับเมื่อลูกค้าอนุมัติแล้วเท่านั้น' : 'แสดงเฉพาะใบที่คุณจัดทำ'}
      actions={can(me, 'vo', 'CREATE') && <Link className="button primary" to="/variation-orders/new">สร้าง VO</Link>}
      list={list} text={(v) => `${v.docNo} ${v.projectCode} ${v.projectName} ${v.reason}`} empty="ยังไม่มีงานเพิ่ม-ลด"
      columns={[
        { head: 'เลขที่', cell: (v) => <><Link to={`/variation-orders/${v.id}`}>{v.docNo}</Link><div className="muted">{VARIATION_KINDS[v.kind]}</div></> },
        { head: 'โครงการ', cell: (v) => v.projectCode },
        { head: 'เหตุผล', cell: (v) => v.reason },
        !me.hidesCost && { head: 'ราคาขาย (บาท)', num: true, cell: (v) => (v.selling && v.kind !== 'REWORK' ? formatBaht(v.selling) : '-') },
        !me.hidesCost && { head: 'ต้นทุน (บาท)', num: true, cell: (v) => (v.control ? formatBaht(v.control) : '-') },
        { head: 'สถานะ', cell: (v) => <Status value={v.status} /> },
      ]} />
  )
}
