import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { hasRole, isSiteStaff, useMe } from '../../app/auth'
import { Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatDate } from '../../lib/format'
import { EQUIPMENT_KINDS } from './equipmentData'

export function EquipmentTransferListPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['equipment-transfers'], queryFn: () => unwrap(api.GET('/api/v1/equipment-transfers')) })
  return (
    <Register title="ใบยืมและใบคืนอุปกรณ์"
      actions={
        <>
          <Link className="button" to="/equipment">ทะเบียนอุปกรณ์</Link>
          {(isSiteStaff(me) || hasRole(me, 'PM')) && <Link className="button primary" to="/equipment/transfers/new">สร้างใบยืมหรือใบคืน</Link>}
        </>
      }
      list={list} text={(t) => `${t.docNo} ${t.projectCode} ${t.projectName} ${t.items} ${t.reason}`} empty="ยังไม่มีใบยืมหรือใบคืน"
      columns={[
        { head: 'เลขที่', cell: (t) => <><Link to={`/equipment/transfers/${t.id}`}>{t.docNo}</Link><div className="muted">{EQUIPMENT_KINDS[t.kind]}</div></> },
        { head: 'โครงการ', cell: (t) => <>{t.projectCode}{t.wbsCode && <div className="muted">{t.wbsCode}</div>}</> },
        { head: 'อุปกรณ์', cell: (t) => t.items },
        { head: 'กำหนดคืน', cell: (t) => (t.plannedReturnOn ? formatDate(t.plannedReturnOn) : '-') },
        { head: 'สถานะ', cell: (t) => <Status value={t.status} /> },
      ]} />
  )
}
