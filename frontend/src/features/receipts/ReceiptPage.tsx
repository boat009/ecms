import { useQuery } from '@tanstack/react-query'
import { Link, useParams } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Details, ItemCell, Table } from '../../components/Table'
import { ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht, formatDate, formatDateTime, formatQty } from '../../lib/format'
import { SyncTags } from '../reports/SyncTags'
import { useAction } from '../../lib/useSave'

const RESOLUTIONS = { RETURN_TO_VENDOR: 'คืนส่วนเกินให้ผู้ขาย', AMEND_PO: 'แก้ PO ให้ครอบคลุมส่วนเกิน' }

export function ReceiptPage() {
  const { id = '' } = useParams()
  const me = useMe()
  const { data: r, error } = useQuery({ queryKey: ['receipt', id], queryFn: () => unwrap(api.GET('/api/v1/goods-receipts/{id}', { params: { path: { id } } })) })
  const resolve = useAction(({ exceptionId, resolution }: { exceptionId: string; resolution: keyof typeof RESOLUTIONS }) =>
    unwrap(api.POST('/api/v1/goods-receipts/{id}/exceptions/{exceptionId}/resolve', { params: { path: { id, exceptionId } }, body: { resolution } })))
  if (error) return <ErrorNote error={error} />
  if (!r) return <Loading />
  return (
    <>
      <PageHeader title={r.docNo} detail={<><Status value={r.status} /> <SyncTags {...r} /></>} />
      <ErrorNote error={resolve.error} withFields />
      <section className="card">
        <Details items={[
          ['ประเภท', r.kind === 'RECEIPT' ? 'รับของ' : 'คืนผู้ขาย'],
          ['ใบสั่งซื้อ', can(me, 'po', 'READ') ? <Link to={`/purchase-orders/${r.poId}`}>{r.poDocNo}</Link> : r.poDocNo],
          ['คู่ค้า', r.vendorName],
          ['คลัง', r.warehouseName],
          ['ใบส่งของ', r.deliveryNoteNo],
          ['วันที่', formatDate(r.documentDate)],
          ['ตรวจรับบนเครื่องเมื่อ', r.deviceCapturedAt && formatDateTime(r.deviceCapturedAt)],
          ['วันที่ลงบัญชี', r.postingDate !== r.documentDate && formatDate(r.postingDate)],
          ['ผู้รับ', r.receivedBy],
          ['เหตุผลที่รับแทน', r.substituteReason],
          ['หมายเหตุ', r.note],
        ]} />
        <Table rows={r.lines} rowKey={(l) => l.poLineId}
          columns={[
            { head: 'รายการ', cell: (l) => <ItemCell name={l.itemName} code={l.itemCode} /> },
            { head: 'จำนวน', num: true, cell: (l) => `${formatQty(l.qty)} ${l.unit}` },
            !me.hidesCost && { head: 'มูลค่า (บาท)', num: true, cell: (l) => l.value && formatBaht(l.value) },
          ]} />
      </section>
      {r.photos.length > 0 && (
        <section className="card">
          <h2>รูปหลักฐาน {r.photos.length} รูป</h2>
          <div className="photos">
            {r.photos.map((p) => {
              const src = `/api/v1/goods-receipts/${r.id}/photos/${p.id}`
              return (
                <figure key={p.id}>
                  <a href={src} target="_blank" rel="noreferrer"><img src={src} alt={`รูปรับของ ถ่ายเมื่อ ${formatDateTime(p.deviceCapturedAt)}`} loading="lazy" /></a>
                  <figcaption>
                    <div className="muted">{formatDateTime(p.deviceCapturedAt)}</div>
                    {p.latitude !== null && p.longitude !== null && <div className="muted">พิกัด {p.latitude.toFixed(5)}, {p.longitude.toFixed(5)}</div>}
                    <SyncTags {...p} />
                  </figcaption>
                </figure>
              )
            })}
          </div>
        </section>
      )}
      {r.exceptions.length > 0 && (
        <section className="card">
          <h2>ส่วนที่รับเกินใบสั่งซื้อ</h2>
          <p className="muted">ส่วนเกินยังไม่เข้าสต็อกจนกว่าจะตัดสิน</p>
          <Table rows={r.exceptions} rowKey={(x) => x.id}
            columns={[
              { head: 'รายการ', cell: (x) => <ItemCell name={x.itemName} code={x.itemCode} /> },
              { head: 'เกิน', num: true, cell: (x) => `${formatQty(x.excessQty)} ${x.unit}` },
              {
                head: 'การตัดสิน',
                cell: (x) => {
                  if (x.resolution) return <>{RESOLUTIONS[x.resolution]}<div className="muted">{x.resolvedBy} {x.resolvedAt && formatDateTime(x.resolvedAt)}</div></>
                  if (!r.canResolve) return r.warehouseName.includes('HQ') ? 'รอผู้จัดการคลัง' : 'รอผู้จัดการโครงการ'
                  return (
                    <span className="actions">
                      {(['RETURN_TO_VENDOR', 'AMEND_PO'] as const).map((resolution) => (
                        <button key={resolution} type="button" disabled={resolve.isPending} onClick={() => resolve.mutate({ exceptionId: x.id, resolution })}>{RESOLUTIONS[resolution]}</button>
                      ))}
                    </span>
                  )
                },
              },
            ]} />
        </section>
      )}
    </>
  )
}
