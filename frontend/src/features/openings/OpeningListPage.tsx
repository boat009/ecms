import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatBaht, formatDate } from '../../lib/format'
import { SCOPES } from './openingData'

export function OpeningListPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['openings'], queryFn: () => unwrap(api.GET('/api/v1/opening-balances')) })
  return (
    <Register title="ยอดยกมา" detail="นำเข้ายอดของโครงการและคลังที่มีอยู่ก่อนใช้ระบบ ล็อกถาวรเมื่อผู้เกี่ยวข้องรับรองครบ"
      actions={can(me, 'opening_balance', 'CREATE') && <Link className="button primary" to="/opening-balances/new">นำเข้ายอดยกมา</Link>}
      list={list} text={(o) => `${o.docNo} ${o.targetCode} ${o.targetName}`} empty="ยังไม่มียอดยกมา"
      columns={[
        { head: 'เลขที่', cell: (o) => <><Link to={`/opening-balances/${o.id}`}>{o.docNo}</Link><div className="muted">{SCOPES[o.scope]}</div></> },
        { head: 'โครงการหรือคลัง', cell: (o) => <>{o.targetCode}<div className="muted">{o.targetName}</div></> },
        { head: 'ณ วันที่', cell: (o) => formatDate(o.asOf) },
        { head: 'ยอดนำเข้า (บาท)', num: true, cell: (o) => formatBaht(o.importedTotal) },
        { head: 'งบทดลอง (บาท)', num: true, cell: (o) => <span className={Number(o.importedTotal) === Number(o.trialBalance) ? '' : 'over'}>{formatBaht(o.trialBalance)}</span> },
        { head: 'สถานะ', cell: (o) => <Status value={o.status} /> },
      ]} />
  )
}
