import { useState } from 'react'
import { Link, useNavigate, useSearchParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { ItemCell } from '../../components/Table'
import { Empty, ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { decimalOnly } from '../../lib/decimal'
import { formatQty, todayInBangkok } from '../../lib/format'
import { useSave } from '../../lib/useSave'
import { isQty } from '../../components/ItemLines'
import { useReceivable } from './receiptData'

export function ReceiptFormPage() {
  const [query, setQuery] = useSearchParams()
  const kind = query.get('kind') === 'VENDOR_RETURN' ? 'VENDOR_RETURN' : 'RECEIPT'
  const title = kind === 'RECEIPT' ? 'รับของ' : 'คืนของให้ผู้ขาย'
  const orders = useReceivable(kind)
  if (orders.error) return <ErrorNote error={orders.error} />
  if (!orders.data) return <Loading />
  const open = orders.data.filter((o) => !o.blocked)
  const order = open.find((o) => o.poId === query.get('po'))
  return (
    <>
      <PageHeader title={title} detail={kind === 'RECEIPT' ? 'กรอกจำนวนที่นับได้จริง ของเข้าสต็อกทันทีที่บันทึก' : 'ตัดของออกจากสต็อกและคืนยอดให้ใบสั่งซื้อทันทีที่บันทึก'} />
      {open.length === 0 ? <Empty>{kind === 'RECEIPT' ? 'ไม่มีใบสั่งซื้อที่รอรับของ' : 'ไม่มีใบสั่งซื้อที่คืนของได้'}</Empty> : (
        <div className="card form">
          <Field label="ใบสั่งซื้อ">
            <select value={order?.poId ?? ''} onChange={(e) => setQuery({ kind, po: e.target.value }, { replace: true })}>
              <option value="">เลือกใบสั่งซื้อ</option>
              {open.map((o) => <option key={o.poId} value={o.poId}>{o.docNo} {o.vendorName} ({o.warehouseName})</option>)}
            </select>
          </Field>
        </div>
      )}
      {order && <ReceiptForm key={order.poId} order={order} kind={kind} />}
    </>
  )
}

function ReceiptForm({ order, kind }: { order: Schemas['Receivable']; kind: Schemas['ReceiptKind'] }) {
  const navigate = useNavigate()
  const receiving = kind === 'RECEIPT'
  const [deliveryNoteNo, setDeliveryNoteNo] = useState('')
  const [documentDate, setDocumentDate] = useState(todayInBangkok())
  const [note, setNote] = useState('')
  const [substituteReason, setSubstituteReason] = useState('')
  const [qty, setQty] = useState<Record<string, string>>({})
  const { save, isPending, error, fields } = useSave(
    (body: Schemas['ReceiptInput'], key) => unwrap(api.POST('/api/v1/goods-receipts', { params: { header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`/goods-receipts/${saved.id}`),
  )
  const available = order.lines.filter((l) => Number(receiving ? l.maxQty : l.returnableQty) > 0)
  const used = available.filter((l) => qty[l.poLineId])
  const ready = deliveryNoteNo.trim() && used.length > 0 && used.every((l) => isQty(qty[l.poLineId] ?? '')) && (receiving || note.trim()) && (!order.substitute || substituteReason.trim())
  return (
    <form className="card form" noValidate onSubmit={(e) => {
      e.preventDefault()
      save({ poId: order.poId, kind, deliveryNoteNo, documentDate, note, substituteReason, lines: used.map((l) => ({ poLineId: l.poLineId, qty: qty[l.poLineId] ?? '' })) })
    }}>
      <ErrorNote error={error} />
      <div className="grid">
        <Field label={receiving ? 'เลขที่ใบส่งของ' : 'เลขที่เอกสารคืนของ'} error={fields.deliveryNoteNo}><input value={deliveryNoteNo} onChange={(e) => setDeliveryNoteNo(e.target.value)} required /></Field>
        <Field label={receiving ? 'วันที่รับ' : 'วันที่คืน'} error={fields.documentDate}><input type="date" max={todayInBangkok()} value={documentDate} onChange={(e) => setDocumentDate(e.target.value)} required /></Field>
        <Field label={receiving ? 'หมายเหตุ (ถ้ามี)' : 'เหตุผลที่คืน'} error={fields.note}><input value={note} onChange={(e) => setNote(e.target.value)} /></Field>
        {order.substitute && <Field label="เหตุผลที่ทำแทนผู้รับของประจำ" error={fields.substituteReason}><input value={substituteReason} onChange={(e) => setSubstituteReason(e.target.value)} required /></Field>}
      </div>
      {fields.lines && <p className="field-error">{fields.lines}</p>}
      <div className="table-wrap">
        <table className="edit-table">
          <thead><tr><th>รายการ</th><th className="num">สั่ง</th><th className="num">รับแล้ว</th><th className="num">{receiving ? 'รับได้อีกไม่เกิน' : 'คืนได้ไม่เกิน'}</th><th className="num">{receiving ? 'นับได้' : 'คืน'}</th></tr></thead>
          <tbody>
            {available.map((l) => {
              const i = used.indexOf(l)
              const problem = i >= 0 ? fields[`lines.${i}.qty`] : undefined
              return (
                <tr key={l.poLineId} className={problem ? 'invalid' : ''}>
                  <td><ItemCell name={l.itemName} code={l.itemCode} />{problem && <div className="field-error">{problem}</div>}</td>
                  <td className="num">{formatQty(l.qty)} {l.unit}</td>
                  <td className="num">{formatQty(l.receivedQty)}</td>
                  <td className="num">{formatQty(receiving ? l.maxQty : l.returnableQty)}</td>
                  <td className="num"><input aria-label={`จำนวน ${l.itemName}`} inputMode="decimal" value={qty[l.poLineId] ?? ''} onChange={(e) => setQty({ ...qty, [l.poLineId]: decimalOnly(e.target.value) })} /></td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
      <div className="actions">
        <button type="submit" className="primary" disabled={isPending || !ready}>{receiving ? 'บันทึกรับของ' : 'บันทึกคืนของ'}</button>
        <Link className="button" to="/goods-receipts">ยกเลิก</Link>
      </div>
    </form>
  )
}
