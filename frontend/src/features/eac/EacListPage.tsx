import { Link } from 'react-router'
import { can, useMe } from '../../app/auth'
import { Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { subtract } from '../../lib/decimal'
import { formatBaht, formatMonth } from '../../lib/format'
import { useEacs } from './useEac'

export function EacListPage() {
  const me = useMe()
  const list = useEacs()
  return (
    <Register title="ประมาณการต้นทุนเมื่อแล้วเสร็จ (EAC)" detail="ทบทวนทุกโครงการทุกเดือน ต้องอนุมัติก่อนรับรู้รายได้ของเดือนนั้น"
      actions={can(me, 'eac', 'CREATE') && <Link className="button primary" to="/eac/new">ทบทวน EAC</Link>}
      list={list} text={(e) => `${e.docNo} ${e.projectCode} ${e.projectName} ${formatMonth(e.period)}`} empty="ยังไม่มีการทบทวน EAC"
      columns={[
        { head: 'งวด', cell: (e) => <><Link to={`/eac/${e.id}`}>{formatMonth(e.period)}</Link><div className="muted">{e.docNo}</div></> },
        { head: 'โครงการ', cell: (e) => <>{e.projectCode}<div className="muted">{e.projectName}</div></> },
        { head: 'ต้นทุนถึงงวดนี้ (บาท)', num: true, cell: (e) => formatBaht(e.actual) },
        { head: 'EAC (บาท)', num: true, cell: (e) => formatBaht(e.total) },
        { head: 'ต่างจากงบ (บาท)', num: true, cell: (e) => { const d = subtract(e.control, e.total, 2); return <span className={d.startsWith('-') ? 'over' : ''}>{formatBaht(d)}</span> } },
        { head: 'สถานะ', cell: (e) => <Status value={e.status} /> },
      ]} />
  )
}
