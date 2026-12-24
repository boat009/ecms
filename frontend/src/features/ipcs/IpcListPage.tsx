import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatBaht, formatDate } from '../../lib/format'

export function IpcListPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['ipcs'], queryFn: () => unwrap(api.GET('/api/v1/ipcs')) })
  return (
    <Register title="งวดงานผู้รับเหมาช่วง (IPC)" detail="เบิกตามผลงานสะสม ต้องมีผลตรวจ QC ผ่านและไม่มี NCR ค้าง"
      actions={can(me, 'subcon_ipc', 'UPDATE') && <Link className="button primary" to="/ipcs/new">เบิกงวดงาน</Link>}
      list={list} text={(i) => `${i.docNo} ${i.contractDocNo} ${i.projectCode} ${i.projectName} ${i.vendorName}`} empty="ยังไม่มีการเบิกงวดงาน"
      columns={[
        { head: 'เลขที่', cell: (i) => <><Link to={`/ipcs/${i.id}`}>{i.docNo}</Link><div className="muted">{i.contractDocNo} งวดที่ {i.periodNo}</div></> },
        { head: 'ผู้รับเหมา', cell: (i) => i.vendorName },
        { head: 'โครงการ', cell: (i) => i.projectCode },
        { head: 'วันที่', cell: (i) => formatDate(i.documentDate) },
        !me.hidesCost && { head: 'มูลค่างาน (บาท)', num: true, cell: (i) => i.gross && formatBaht(i.gross) },
        !me.hidesCost && { head: 'จ่ายสุทธิ (บาท)', num: true, cell: (i) => i.net && formatBaht(i.net) },
        { head: 'สถานะ', cell: (i) => <Status value={i.status} /> },
      ]} />
  )
}
