import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatDate } from '../../lib/format'
import { RISK_LEVELS } from './riskLevels'

export function SafetyListPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['safety-reports'], queryFn: () => unwrap(api.GET('/api/v1/safety-reports')) })
  return (
    <Register title="ความปลอดภัย" detail="จุดเสี่ยงระดับสูงแจ้ง PM ทันทีที่บันทึก"
      actions={can(me, 'safety', 'CREATE') && <Link className="button primary" to="/safety-reports/new">บันทึกจุดเสี่ยง</Link>}
      list={list} text={(s) => `${s.docNo} ${s.projectCode} ${s.projectName} ${s.location} ${s.finding}`} empty="ยังไม่มีรายงานความปลอดภัย"
      columns={[
        { head: 'เลขที่', cell: (s) => <><Link to={`/safety-reports/${s.id}`}>{s.docNo}</Link><div className="muted">{formatDate(s.reportDate)}</div></> },
        { head: 'โครงการ', cell: (s) => s.projectCode },
        { head: 'สิ่งที่พบ', cell: (s) => <>{s.finding}<div className="muted">{s.location}</div></> },
        { head: 'ความเสี่ยง', cell: (s) => <span className={`tag ${RISK_LEVELS[s.riskLevel][1]}`}>{RISK_LEVELS[s.riskLevel][0]}</span> },
        { head: 'รูป', num: true, cell: (s) => s.photoCount },
        { head: 'สถานะ', cell: (s) => <Status value={s.status} /> },
      ]} />
  )
}
