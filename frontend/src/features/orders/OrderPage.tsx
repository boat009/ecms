import { useState } from 'react'
import { Link, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { useMe } from '../../app/auth'
import { ReasonForm } from '../../components/ReasonForm'
import { Details, ItemCell, Table } from '../../components/Table'
import { ErrorNote, Flags, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht, formatDate, formatDateTime, formatPrice, formatQty } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { orderNo, useOrder } from './orderData'

type Closing = 'VOID' | 'SHORT_CLOSE'

const CLOSING = {
  VOID: { title: 'ยกเลิกใบสั่งซื้อ (Void)', detail: 'คืนงบที่ผูกพันไว้ทั้งใบ และใบขอซื้อกลับมาออก PO ใหม่ได้', confirm: 'ยกเลิกใบสั่งซื้อ' },
  SHORT_CLOSE: { title: 'ปิดยอดส่วนที่เหลือ (Short-Close)', detail: 'คืนงบเฉพาะส่วนที่ยังไม่ได้รับของ ถ้ายังต้องการของส่วนนี้ให้เปิดใบขอซื้อใหม่', confirm: 'ปิดยอดส่วนที่เหลือ' },
}

export function OrderPage() {
  const { id = '' } = useParams()
  const me = useMe()
  const { data: o, error } = useOrder(id)
  const [closing, setClosing] = useState<Closing>()
  const params = { path: { id } }
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/purchase-orders/{id}/submit', { params, body: { version } })))
  const cancel = useAction((version: number) => unwrap(api.POST('/api/v1/purchase-orders/{id}/cancel', { params, body: { version } })))
  const close = useAction(({ kind, ...body }: { kind: Closing; reason: string; version: number }) =>
    kind === 'VOID' ? unwrap(api.POST('/api/v1/purchase-orders/{id}/void', { params, body })) : unwrap(api.POST('/api/v1/purchase-orders/{id}/short-close', { params, body })))
  if (error) return <ErrorNote error={error} />
  if (!o) return <Loading />
  const allows = (action: Schemas['OrderAction']) => o.actions.includes(action)
  const busy = submit.isPending || cancel.isPending
  const cheapest = o.quotations[0]

  return (
    <>
      <PageHeader title={orderNo(o)} detail={<><Status value={o.status} /> <Flags tags={o.route?.tags ?? []} /></>}
        actions={
          <>
            {allows('EDIT') && <Link className="button" to="edit">แก้ไข</Link>}
            {allows('AMEND') && <Link className="button" to="amend">แก้ไข PO ที่อนุมัติแล้ว</Link>}
            {allows('CANCEL') && <button type="button" className="danger" disabled={busy} onClick={() => cancel.mutate(o.version)}>ยกเลิกฉบับร่าง</button>}
            {allows('WITHDRAW_AMENDMENT') && <button type="button" disabled={busy} onClick={() => cancel.mutate(o.version)}>กลับไปใช้ฉบับเดิม</button>}
            {allows('VOID') && <button type="button" className="danger" onClick={() => setClosing('VOID')}>ยกเลิก (Void)</button>}
            {allows('SHORT_CLOSE') && <button type="button" className="danger" onClick={() => setClosing('SHORT_CLOSE')}>ปิดยอดส่วนที่เหลือ</button>}
            {allows('SUBMIT') && <button type="button" className="primary" disabled={busy} onClick={() => submit.mutate(o.version)}>ส่งอนุมัติ</button>}
          </>
        } />
      <ErrorNote error={submit.error ?? cancel.error} withFields />
      {closing && allows(closing) && (
        <ReasonForm {...CLOSING[closing]} isPending={close.isPending} error={close.error} onClose={() => setClosing(undefined)}
          onConfirm={(reason) => close.mutate({ kind: closing, reason, version: o.version }, { onSuccess: () => setClosing(undefined) })} />
      )}
      {o.budget && (
        <p className={`note ${Number(o.budget.required) > Number(o.budget.remaining) ? 'bad' : 'warn'}`}>
          {o.projectCode ? `งบคงเหลือของ ${o.wbsCode} ${o.wbsName}` : 'งบคลังกลางคงเหลือ'} {formatBaht(o.budget.remaining)} บาท ใบนี้ใช้เพิ่ม {formatBaht(o.budget.required)} บาท
          {Number(o.budget.openRequisitions) > 0 && ` และมีใบขอซื้ออื่นที่อนุมัติแล้วยังไม่ออก PO อีก ${formatBaht(o.budget.openRequisitions)} บาท`}
        </p>
      )}
      <div className="columns">
        <div className="stack">
          <section className="card">
            <Details items={[
              ['คู่ค้า', `${o.vendorCode} ${o.vendorName}`],
              ['ใบขอซื้อ', <Link to={`${o.prKind === 'SITE' ? '/requisitions' : '/hq-requisitions'}/${o.prId}`}>{o.prDocNo}</Link>],
              ['ส่งที่', o.deliverTo],
              ['WBS', o.wbsCode && `${o.wbsCode} ${o.wbsName}`],
              ['กำหนดส่ง', formatDate(o.deliveryDate)],
              ['เงื่อนไขชำระเงิน', o.paymentTerms],
              ['ผู้จัดทำ', o.createdBy],
              ['เหตุผลที่ไม่มีคู่เทียบ', o.singleSourceReason],
              ['เหตุผลที่ปิด', o.closeReason],
            ]} />
            <Table rows={o.lines} rowKey={(l) => l.id}
              columns={[
                { head: 'รายการ', cell: (l) => <ItemCell name={l.itemName} code={l.itemCode} /> },
                { head: 'สั่ง', num: true, cell: (l) => `${formatQty(l.qty)} ${l.unit}` },
                { head: 'รับแล้ว', num: true, cell: (l) => formatQty(l.receivedQty) },
                !me.hidesCost && { head: 'ราคาต่อหน่วย', num: true, cell: (l) => l.unitPrice && formatPrice(l.unitPrice) },
                !me.hidesCost && { head: 'รวม (บาท)', num: true, cell: (l) => l.amount && formatBaht(l.amount) },
              ]}
              foot={o.total && o.vat && (
                <>
                  <tr><th colSpan={4}>รวม ไม่รวม VAT</th><td className="num">{formatBaht(o.total)}</td></tr>
                  <tr><th colSpan={4}>VAT</th><td className="num">{formatBaht(o.vat)}</td></tr>
                </>
              )} />
          </section>
          {cheapest && o.total && (
            <section className="card">
              <h2>เทียบราคา</h2>
              <Table rowKey={(q) => q.vendorName}
                rows={[{ vendorName: o.vendorName, total: o.total, validUntil: null, chosen: true }, ...o.quotations.map((q) => ({ ...q, chosen: false }))].sort((a, b) => Number(a.total) - Number(b.total))}
                columns={[
                  { head: 'ผู้เสนอราคา', cell: (q) => <>{q.vendorName} {q.chosen && <span className="tag ok">เลือก</span>}</> },
                  { head: 'ราคารวม (บาท)', num: true, cell: (q) => formatBaht(q.total) },
                  { head: 'ยืนราคาถึง', cell: (q) => (q.validUntil ? formatDate(q.validUntil) : '-') },
                ]} />
            </section>
          )}
          {o.receipts.length > 0 && (
            <section className="card">
              <h2>การรับของ</h2>
              <Table rows={o.receipts} rowKey={(r) => r.id}
                columns={[
                  { head: 'เลขที่', cell: (r) => <Link to={`/goods-receipts/${r.id}`}>{r.docNo}</Link> },
                  { head: 'ประเภท', cell: (r) => (r.kind === 'RECEIPT' ? 'รับของ' : 'คืนผู้ขาย') },
                  { head: 'วันที่', cell: (r) => formatDate(r.documentDate) },
                  { head: 'ผู้รับ', cell: (r) => r.receivedBy },
                  { head: 'สถานะ', cell: (r) => <Status value={r.status} /> },
                ]} />
            </section>
          )}
          {o.revisions.length > 0 && (
            <section className="card">
              <h2>ประวัติแก้ไข</h2>
              <Table rows={o.revisions} rowKey={(r) => r.revision}
                columns={[
                  { head: 'ฉบับก่อนแก้', cell: (r) => (r.revision === 0 ? 'ฉบับแรก' : `แก้ไขครั้งที่ ${r.revision}`) },
                  { head: 'เหตุผล', cell: (r) => <>{r.reason}<div className="muted">{r.createdBy} · {formatDateTime(r.createdAt)}</div></> },
                  !me.hidesCost && { head: 'ยอดเดิม (บาท)', num: true, cell: (r) => r.total && formatBaht(r.total) },
                ]} />
            </section>
          )}
        </div>
        {o.route && <ApprovalPanel key={o.route.id} route={o.route} />}
      </div>
    </>
  )
}
