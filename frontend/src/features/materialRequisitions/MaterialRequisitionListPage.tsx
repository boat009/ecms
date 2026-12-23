import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { hasRole, isSiteStaff, useMe } from '../../app/auth'
import { Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatBaht, formatDate, formatDateTime } from '../../lib/format'

export function MaterialRequisitionListPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['mrs'], queryFn: () => unwrap(api.GET('/api/v1/material-requisitions')) })
  return (
    <Register title="ใบเบิกจากคลัง HQ" detail="ขอวัสดุจากคลังกลางไปใช้ที่โครงการ ของถูกจองเมื่ออนุมัติครบ"
      actions={(isSiteStaff(me) || hasRole(me, 'PM')) && <Link className="button primary" to="/material-requisitions/new">สร้างใบเบิก</Link>}
      list={list} text={(m) => `${m.docNo} ${m.projectCode} ${m.wbsCode} ${m.purpose}`} empty="ยังไม่มีใบเบิก"
      columns={[
        { head: 'เลขที่', cell: (m) => <><Link to={`/material-requisitions/${m.id}`}>{m.docNo}</Link><div className="muted">{m.purpose}</div></> },
        { head: 'โครงการ', cell: (m) => <>{m.projectCode}<div className="muted">{m.wbsCode} {m.wbsName}</div></> },
        { head: 'ต้องการใช้', cell: (m) => formatDate(m.neededBy) },
        { head: 'ผู้ขอ', cell: (m) => m.createdBy },
        !me.hidesCost && { head: 'ยอด (บาท)', num: true, cell: (m) => m.total && formatBaht(m.total) },
        {
          head: 'สถานะ',
          cell: (m) => (
            <>
              <Status value={m.status} /> {m.overBudget && <span className="tag bad">เกินงบ</span>}
              {m.status === 'APPROVED_RESERVED' && m.expiresAt && <div className="muted">จองถึง {formatDateTime(m.expiresAt)}</div>}
            </>
          ),
        },
      ]} />
  )
}
