import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { useFilter } from '../../components/Filters'
import { Empty, ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { VENDOR_TYPES } from './vendorData'

export function VendorListPage() {
  const me = useMe()
  const readsAll = can(me, 'vendor', 'READ')
  const list = useQuery({ queryKey: ['vendors'], queryFn: () => unwrap(api.GET('/api/v1/vendors')) })
  const { rows, filters } = useFilter(list.data, (v) => `${v.code} ${v.name} ${v.taxId}`)
  return (
    <>
      <PageHeader title="คู่ค้า" detail={readsAll ? 'ผู้ขายวัสดุและผู้รับเหมาช่วง' : 'แสดงเฉพาะคำขอเปิดคู่ค้าที่คุณส่ง'}
        actions={can(me, 'vendor', 'CREATE') && <Link className="button primary" to="/vendors/new">{can(me, 'vendor', 'UPDATE') ? 'เพิ่มคู่ค้า' : 'ขอเปิดคู่ค้า'}</Link>} />
      <ErrorNote error={list.error} />
      {list.isPending && <Loading />}
      {filters}
      {list.data && rows.length === 0 && <Empty>ไม่พบคู่ค้า</Empty>}
      {rows.length > 0 && (
        <div className="table-wrap">
          <table>
            <thead><tr><th>รหัส</th><th>ชื่อ</th><th>เลขผู้เสียภาษี</th><th>ประเภท</th><th className="num">เครดิต (วัน)</th><th>สถานะ</th></tr></thead>
            <tbody>
              {rows.map((v) => (
                <tr key={v.id}>
                  <td><Link to={`/vendors/${v.id}`}>{v.code}</Link></td>
                  <td>{v.name}{v.requestedBy && <div className="muted">ขอโดย {v.requestedBy}</div>}</td>
                  <td>{v.taxId}<div className="muted">สาขา {v.branchNo}</div></td>
                  <td>{VENDOR_TYPES[v.vendorType]}</td>
                  <td className="num">{v.creditDays}</td>
                  <td><Status value={v.status} /></td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  )
}
