import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { useFilter } from '../../components/Filters'
import { Empty, ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht, formatDate } from '../../lib/format'
import { ExpiryDate } from './ExpiryDate'

export function ContractListPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['contracts'], queryFn: () => unwrap(api.GET('/api/v1/contracts')) })
  const { rows, filters } = useFilter(list.data, (c) => `${c.contractNo} ${c.projectCode} ${c.projectName} ${c.clientName}`)
  return (
    <>
      <PageHeader title="สัญญาลูกค้า" detail="มูลค่าสัญญาถูกล็อกเมื่ออนุมัติ การเปลี่ยนแปลงหลังจากนั้นทำผ่านงานเพิ่ม-ลด (VO)"
        actions={can(me, 'contract', 'CREATE') && <Link className="button primary" to="/contracts/new">บันทึกสัญญา</Link>} />
      <ErrorNote error={list.error} />
      {list.isPending && <Loading />}
      {filters}
      {list.data && rows.length === 0 && <Empty>ไม่พบสัญญา</Empty>}
      {rows.length > 0 && (
        <div className="table-wrap">
          <table>
            <thead><tr><th>เลขที่สัญญา</th><th>โครงการ</th><th className="num">มูลค่า (บาท)</th><th>ส่งมอบ</th><th>LG ที่หมดอายุก่อน</th><th>สถานะ</th></tr></thead>
            <tbody>
              {rows.map((c) => (
                <tr key={c.id}>
                  <td><Link to={`/contracts/${c.id}`}>{c.contractNo}</Link></td>
                  <td>{c.projectCode} {c.projectName}<div className="muted">{c.clientName}</div></td>
                  <td className="num">{formatBaht(c.originalValue)}{Number(c.approvedVoValue) !== 0 && <div className="muted">VO {formatBaht(c.approvedVoValue)}</div>}</td>
                  <td>{formatDate(c.deliveryDate)}</td>
                  <td>{c.nextGuaranteeExpiry ? <ExpiryDate value={c.nextGuaranteeExpiry} /> : '-'}</td>
                  <td><Status value={c.status} /></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  )
}
