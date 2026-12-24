import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatBaht, formatDate, formatQty } from '../../lib/format'

export function TimesheetListPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['timesheets'], queryFn: () => unwrap(api.GET('/api/v1/timesheets')) })
  return (
    <Register title="ลงเวลาแรงงานและเครื่องจักร" detail="เมื่อ PM อนุมัติ ระบบคิดต้นทุนตามอัตราจาก HR แล้วลงต้นทุนของแต่ละ WBS"
      actions={can(me, 'timesheet', 'CREATE') && <Link className="button primary" to="/timesheets/new">ลงเวลา</Link>}
      list={list} text={(t) => `${t.docNo} ${t.projectCode} ${t.projectName} ${t.createdBy}`} empty="ยังไม่มีใบลงเวลา"
      columns={[
        { head: 'เลขที่', cell: (t) => <><Link to={`/timesheets/${t.id}`}>{t.docNo}</Link><div className="muted">{t.createdBy}</div></> },
        { head: 'วันที่ทำงาน', cell: (t) => formatDate(t.workDate) },
        { head: 'โครงการ', cell: (t) => t.projectCode },
        { head: 'คนและเครื่องจักร', num: true, cell: (t) => t.workers },
        { head: 'ชั่วโมงรวม', num: true, cell: (t) => formatQty(t.hours) },
        !me.hidesCost && { head: 'ต้นทุน (บาท)', num: true, cell: (t) => (t.cost ? formatBaht(t.cost) : '-') },
        { head: 'สถานะ', cell: (t) => <Status value={t.status} /> },
      ]} />
  )
}
