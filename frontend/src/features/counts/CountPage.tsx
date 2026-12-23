import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { hasRole, isSiteStaff, useMe } from '../../app/auth'
import { Details, ItemCell, Table } from '../../components/Table'
import { ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { decimalOnly } from '../../lib/decimal'
import { formatDate, formatDateTime, formatQty } from '../../lib/format'
import { useAction } from '../../lib/useSave'

export function CountPage() {
  const { id = '' } = useParams()
  const me = useMe()
  const { data: n, error } = useQuery({ queryKey: ['count', id], queryFn: () => unwrap(api.GET('/api/v1/stock-counts/{id}', { params: { path: { id } } })) })
  const act = useAction(({ action, version }: { action: 'confirm' | 'reject' | 'cancel'; version: number }) => {
    const request = { params: { path: { id } }, body: { version } }
    if (action === 'confirm') return unwrap(api.POST('/api/v1/stock-counts/{id}/confirm', request))
    if (action === 'reject') return unwrap(api.POST('/api/v1/stock-counts/{id}/reject', request))
    return unwrap(api.POST('/api/v1/stock-counts/{id}/cancel', request))
  })
  if (error) return <ErrorNote error={error} />
  if (!n) return <Loading />
  const run = (action: 'confirm' | 'reject' | 'cancel') => act.mutate({ action, version: n.version })
  const keeper = isSiteStaff(me) || hasRole(me, 'WAREHOUSE_OFFICER')
  const revealed = n.lines.some((l) => l.systemQty !== null)
  return (
    <>
      <PageHeader title={n.docNo} detail={<Status value={n.status} />}
        actions={
          <>
            {n.actions.includes('CANCEL') && <button type="button" className="danger" disabled={act.isPending} onClick={() => run('cancel')}>ยกเลิกการตรวจนับ</button>}
            {n.actions.includes('RECOUNT') && <button type="button" disabled={act.isPending} onClick={() => run('reject')}>ให้นับใหม่</button>}
            {n.actions.includes('CONFIRM') && <button type="button" className="primary" disabled={act.isPending} onClick={() => run('confirm')}>ยืนยันว่านับร่วมกันแล้ว</button>}
          </>
        } />
      <ErrorNote error={act.error} withFields />
      <section className="card">
        <Details items={[
          ['คลัง', n.warehouseName], ['วันที่นับ', formatDate(n.countDate)], ['ผู้นับ', n.counter], ['ผู้ร่วมนับ', n.witness],
          ['ส่งผลเมื่อ', n.submittedAt && formatDateTime(n.submittedAt)], ['ยืนยันเมื่อ', n.reconciledAt && formatDateTime(n.reconciledAt)],
        ]} />
      </section>
      {n.actions.includes('COUNT') ? <CountForm key={n.version} count={n} /> : (
        <Table rows={n.lines} rowKey={(l) => l.itemId}
          columns={[
            { head: 'สินค้า', cell: (l) => <ItemCell name={l.itemName} code={l.itemCode} /> },
            { head: 'นับได้', num: true, cell: (l) => (l.countedQty === null ? '-' : `${formatQty(l.countedQty)} ${l.unit}`) },
            revealed && { head: 'ในระบบ', num: true, cell: (l) => l.systemQty && formatQty(l.systemQty) },
            revealed && { head: 'ส่วนต่าง', num: true, cell: (l) => l.difference && <span className={Number(l.difference) === 0 ? 'muted' : 'over strong'}>{Number(l.difference) > 0 && '+'}{formatQty(l.difference)}</span> },
            n.status === 'RECONCILED' && keeper && {
              head: 'ดำเนินการ',
              cell: (l) => {
                if (Number(l.difference) < 0) return <Link className="button" to={`/stock-adjustments/new?kind=WRITE_OFF&count=${n.id}&warehouse=${n.warehouseId}&item=${l.itemId}&qty=${(l.difference ?? '').slice(1)}`}>ทำใบตัดสูญหาย</Link>
                return Number(l.difference) > 0 ? 'ตรวจเอกสารรับจ่ายที่ตกหล่น' : '-'
              },
            },
          ]} />
      )}
    </>
  )
}

function CountForm({ count: n }: { count: Schemas['Count'] }) {
  const [counted, setCounted] = useState<Record<string, string>>(() => Object.fromEntries(n.lines.map((l) => [l.itemId, l.countedQty ?? ''])))
  const save = useAction((submit: boolean) =>
    unwrap(api.PUT('/api/v1/stock-counts/{id}', { params: { path: { id: n.id } }, body: { submit, version: n.version, lines: n.lines.map((l) => ({ itemId: l.itemId, countedQty: counted[l.itemId] || null })) } })))
  const left = n.lines.filter((l) => !counted[l.itemId]).length
  return (
    <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save.mutate(true) }}>
      <ErrorNote error={save.error} withFields />
      <div className="table-wrap">
        <table className="edit-table">
          <thead><tr><th>สินค้า</th><th>หน่วย</th><th className="num">นับได้</th></tr></thead>
          <tbody>
            {n.lines.map((l) => (
              <tr key={l.itemId}>
                <td><ItemCell name={l.itemName} code={l.itemCode} /></td>
                <td>{l.unit}</td>
                <td className="num"><input aria-label={`นับได้ ${l.itemName}`} inputMode="decimal" value={counted[l.itemId]} onChange={(e) => setCounted({ ...counted, [l.itemId]: decimalOnly(e.target.value) })} /></td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      <p className="muted">{left > 0 ? `ยังไม่ได้กรอก ${left} รายการ ถ้าไม่มีของให้กรอก 0` : 'กรอกครบแล้ว ส่งผลแล้วคลังจะเปิดรับจ่ายตามปกติ'}</p>
      <div className="actions">
        <button type="submit" className="primary" disabled={save.isPending || left > 0}>ส่งผลนับ</button>
        <button type="button" disabled={save.isPending} onClick={() => save.mutate(false)}>บันทึกไว้ก่อน</button>
      </div>
    </form>
  )
}
