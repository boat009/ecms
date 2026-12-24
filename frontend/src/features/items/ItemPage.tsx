import { Link, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { useMe } from '../../app/auth'
import { ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatDateTime, formatPrice, formatQty } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { ITEM_TYPES } from './itemTypes'
import { useItem } from './useItem'

export function ItemPage() {
  const { id = '' } = useParams()
  const me = useMe()
  const { data: item, error } = useItem(id)
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/items/{id}/submit', { params: { path: { id } }, body: { version } })))
  if (error) return <ErrorNote error={error} />
  if (!item) return <Loading />

  const inUse = item.status === 'ACTIVE' || item.status === 'INACTIVE'
  const latest = item.revisions[0]
  const change = inUse && latest && ['DRAFT', 'PENDING_APPROVAL', 'RETURNED'].includes(latest.status) ? latest : undefined
  return (
    <>
      <PageHeader title={`${item.code} ${item.name}`} detail={<Status value={item.status} />}
        actions={(item.canEdit || item.canSubmit) && (
          <>
            {item.canEdit && <Link className="button" to="edit">แก้ไข</Link>}
            {item.canSubmit && <button type="button" className="primary" disabled={submit.isPending} onClick={() => submit.mutate(item.version)}>ส่งอนุมัติ</button>}
          </>
        )} />
      <ErrorNote error={submit.error} withFields />
      <div className="columns">
        <div className="stack">
          <section className="card">
            {change && <><h2>การแก้ไขครั้งนี้ <Status value={change.status} /></h2><p className="muted">ค่าปัจจุบันใช้งานต่อจนกว่าการแก้ไขจะได้รับอนุมัติ</p></>}
            <Content current={item} change={change} active={item.status === 'ACTIVE'} />
            {change && <p>เหตุผล: {change.reason}</p>}
          </section>
          <section className="card">
            <h2>ประวัติการแก้ไข</h2>
            <div className="table-wrap">
              <table>
                <thead><tr><th>ครั้งที่</th><th>เหตุผล</th>{!me.hidesCost && <th className="num">ราคาอ้างอิง</th>}<th>ผู้จัดทำ</th><th>สถานะ</th></tr></thead>
                <tbody>
                  {item.revisions.map((r) => (
                    <tr key={r.revision}>
                      <td>{r.revision}</td>
                      <td>{r.reason || 'สร้างรหัส'}{!r.isActive && <div className="muted">ขอปิดใช้</div>}</td>
                      {!me.hidesCost && <td className="num">{r.referencePrice ? formatPrice(r.referencePrice) : '-'}</td>}
                      <td>{r.createdBy}<div className="muted">{formatDateTime(r.createdAt)}</div></td>
                      <td><Status value={r.status} /></td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          </section>
        </div>
        {item.route && <ApprovalPanel key={item.route.id} route={item.route} />}
      </div>
    </>
  )
}

/** แสดงค่าปัจจุบัน และค่าที่ขอแก้เคียงกันเมื่อมีการแก้ไขค้างอยู่ ผู้อนุมัติจึงเห็นทันทีว่าอะไรเปลี่ยน */
function Content({ current, change, active }: { current: Schemas['ItemDetail']; change: Schemas['ItemRevision'] | undefined; active: boolean }) {
  const { hidesCost } = useMe()
  const describe = (v: Omit<Schemas['ItemRevision'], 'revision' | 'status' | 'reason' | 'createdBy' | 'createdAt'>) => [
    v.name, v.spec || '-', v.unit, ITEM_TYPES[v.itemType], v.referencePrice ? formatPrice(v.referencePrice) : '-', `${formatQty(v.qtyTolerancePct)}%`, v.isActive ? 'เปิดใช้' : 'ปิดใช้',
  ]
  const labels = ['ชื่อ', 'สเปก', 'หน่วย', 'ประเภท', 'ราคาอ้างอิง (บาท)', 'รับเกินได้', 'การใช้งาน']
  const before = describe({ ...current, isActive: active })
  const after = change && describe(change)
  return (
    <div className="table-wrap">
      <table>
        {after && <thead><tr><th>ข้อมูล</th><th>ปัจจุบัน</th><th>ที่ขอแก้</th></tr></thead>}
        <tbody>
          {labels.map((label, i) => (hidesCost && i === 4) || (i === 6 && !after) ? null : (
            <tr key={label}>
              <th scope="row">{label}</th>
              <td>{before[i]}</td>
              {after && <td className={after[i] === before[i] ? '' : 'changed'}>{after[i]}</td>}
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  )
}
