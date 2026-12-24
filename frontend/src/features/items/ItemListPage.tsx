import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { useFilter } from '../../components/Filters'
import { Empty, ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatPrice } from '../../lib/format'
import { ITEM_TYPES } from './itemTypes'

export function ItemListPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['items', 'all'], queryFn: () => unwrap(api.GET('/api/v1/items', { params: { query: { all: true } } })) })
  const { rows, filters } = useFilter(list.data, (i) => `${i.code} ${i.name} ${i.spec}`)
  return (
    <>
      <PageHeader title="รหัสสินค้า" detail="ทะเบียนกลางของวัสดุและอุปกรณ์ ใช้ร่วมกันทุกโครงการ"
        actions={can(me, 'item', 'CREATE') && <Link className="button primary" to="/items/new">เพิ่มรหัสสินค้า</Link>} />
      <ErrorNote error={list.error} />
      {list.isPending && <Loading />}
      {filters}
      {list.data && rows.length === 0 && <Empty>ไม่พบรหัสสินค้า</Empty>}
      {rows.length > 0 && (
        <div className="table-wrap">
          <table>
            <thead>
              <tr><th>รหัส</th><th>ชื่อและสเปก</th><th>หน่วย</th><th>ประเภท</th>{!me.hidesCost && <th className="num">ราคาอ้างอิง (บาท)</th>}<th>สถานะ</th></tr>
            </thead>
            <tbody>
              {rows.map((i) => (
                <tr key={i.id}>
                  <td><Link to={`/items/${i.id}`}>{i.code}</Link></td>
                  <td>{i.name}<div className="muted">{i.spec}</div></td>
                  <td>{i.unit}</td>
                  <td>{ITEM_TYPES[i.itemType]}</td>
                  {!me.hidesCost && <td className="num">{i.referencePrice ? formatPrice(i.referencePrice) : '-'}</td>}
                  <td><Status value={i.status} /> {i.changeStatus && <span className="tag warn">มีการแก้ไขค้างอยู่</span>}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  )
}
