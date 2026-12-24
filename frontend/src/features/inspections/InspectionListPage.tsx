import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatDate } from '../../lib/format'
import { INSPECTION_PURPOSES } from './inspectionData'

export function InspectionListPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['inspections'], queryFn: () => unwrap(api.GET('/api/v1/inspections')) })
  const openNcr = list.data?.filter((i) => i.status === 'NCR_OPEN').length ?? 0
  return (
    <Register title="ตรวจคุณภาพ (QC)" detail="ผลที่ไม่ผ่านจะเปิด NCR และหยุดการเบิกงวดของสัญญานั้นจนกว่าจะปิด"
      actions={can(me, 'inspection', 'CREATE') && <Link className="button primary" to="/inspections/new">บันทึกผลตรวจ</Link>}
      list={list} text={(i) => `${i.docNo} ${i.projectCode} ${i.projectName} ${i.description} ${i.contractDocNo ?? ''} ${i.vendorName ?? ''}`} empty="ยังไม่มีผลตรวจ"
      columns={[
        { head: 'เลขที่', cell: (i) => <><Link to={`/inspections/${i.id}`}>{i.docNo}</Link><div className="muted">{INSPECTION_PURPOSES[i.purpose]}</div></> },
        { head: 'โครงการ', cell: (i) => i.projectCode },
        { head: 'สิ่งที่ตรวจ', cell: (i) => <>{i.description}{(i.contractDocNo ?? i.wbsCode) && <div className="muted">{i.contractDocNo ? `${i.contractDocNo} ${i.vendorName}` : i.wbsCode}</div>}</> },
        { head: 'ตรวจเมื่อ', cell: (i) => (i.inspectedAt ? formatDate(i.inspectedAt) : '-') },
        { head: 'สถานะ', cell: (i) => <Status value={i.status} /> },
      ]}>
      {openNcr > 0 && <p className="note bad">มี NCR ที่ยังไม่ปิด {openNcr} ใบ</p>}
    </Register>
  )
}
