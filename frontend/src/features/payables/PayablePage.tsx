import { useState } from 'react'
import { Link, useParams } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { ReasonForm } from '../../components/ReasonForm'
import { Details, ItemCell, Table } from '../../components/Table'
import { ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht, formatDate, formatPrice, formatQty } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { INVOICE_SOURCES, isPayable, sourcePath, useInvoice } from './payableData'

export function PayablePage() {
  const { id = '' } = useParams()
  const me = useMe()
  const { data: v, error } = useInvoice(id)
  const [form, setForm] = useState<'UNLOCK' | 'CANCEL'>()
  const params = { path: { id } }
  const unlock = useAction((body: { reason: string; version: number }) => unwrap(api.POST('/api/v1/ap-invoices/{id}/unlock', { params, body })))
  const cancel = useAction((body: { reason: string; version: number }) => unwrap(api.POST('/api/v1/ap-invoices/{id}/cancel', { params, body })))
  if (error) return <ErrorNote error={error} />
  if (!v) return <Loading />
  const close = () => setForm(undefined)
  const canPay = can(me, 'ap_payment', 'CREATE') && isPayable(v) && Number(v.open) > 0
  return (
    <>
      <PageHeader title={`ใบแจ้งหนี้ ${v.invoiceNo}`} detail={<>{v.vendorName} <Status value={v.status} /></>}
        actions={
          <>
            {v.actions.includes('CANCEL') && <button type="button" className="danger" onClick={() => setForm('CANCEL')}>ยกเลิกใบแจ้งหนี้</button>}
            {v.actions.includes('UNLOCK') && <button type="button" className="primary" onClick={() => setForm('UNLOCK')}>ขอปลดล็อก</button>}
            {canPay && !v.vendorOnHold && <Link className="button primary" to={`/payments/new?vendor=${v.vendorId}&invoice=${v.id}`}>ทำใบสั่งจ่าย</Link>}
          </>
        } />
      {form === 'UNLOCK' && <ReasonForm title="ขอปลดล็อกการพักจ่าย" detail="ส่งให้ผู้จัดการบัญชีอนุมัติตาม TOA #20 เมื่ออนุมัติแล้วจึงทำใบสั่งจ่ายได้" confirm="ส่งขอปลดล็อก" isPending={unlock.isPending} error={unlock.error}
        onConfirm={(reason) => unlock.mutate({ reason, version: v.version }, { onSuccess: close })} onClose={close} />}
      {form === 'CANCEL' && <ReasonForm title="ยกเลิกใบแจ้งหนี้" detail="ใบรับของจะกลับไปรอตั้งหนี้ใหม่ ใบที่ยกเลิกแล้วเรียกคืนไม่ได้" confirm="ยืนยันยกเลิก" isPending={cancel.isPending} error={cancel.error}
        onConfirm={(reason) => cancel.mutate({ reason, version: v.version }, { onSuccess: close })} onClose={close} />}
      {v.status === 'ON_HOLD_MATCH' && v.holdReason && <p className="note bad">พักจ่าย: {v.holdReason}</p>}
      {v.vendorOnHold && <p className="note warn">คู่ค้ารายนี้ยังจ่ายเงินไม่ได้ เพราะไม่มีบัญชีธนาคารที่อนุมัติแล้ว หรือกำลังตรวจบัญชีใหม่ <Link to={`/vendors/${v.vendorId}`}>ดูคู่ค้า</Link></p>}
      <div className="columns">
        <div className="stack">
          <section className="card">
            <Details items={[
              ['เอกสารต้นทาง', <Link to={sourcePath(v)}>{INVOICE_SOURCES[v.source]} {v.source === 'PO' && v.sourceDocNo}</Link>], ['โครงการ', v.projectCode ?? 'คลัง HQ'],
              ['วันที่ใบแจ้งหนี้', formatDate(v.documentDate)], ['วันที่ลงบัญชี', formatDate(v.postingDate)], ['ครบกำหนดจ่าย', formatDate(v.dueDate)], ['ผู้บันทึก', v.createdBy],
              ['เหตุผลที่พักจ่าย', v.status !== 'ON_HOLD_MATCH' && v.holdReason], ['เหตุผลที่ปลดล็อก', v.unlockReason], ['เหตุผลที่ยกเลิก', v.cancelReason],
            ]} />
            <Details items={[
              ['ยอดก่อน VAT (บาท)', formatBaht(v.net)], ['VAT (บาท)', formatBaht(v.vat)], ['หัก ณ ที่จ่าย (บาท)', formatBaht(v.wht)], ['ยอดจ่ายสุทธิ (บาท)', <b>{formatBaht(v.payable)}</b>],
              ['อนุมัติจ่ายแล้ว (บาท)', formatBaht(v.approved)], ['อยู่ในใบสั่งจ่ายที่รออนุมัติ (บาท)', formatBaht(v.inPayment)],
            ]} />
          </section>
          {v.lines.length > 0 && (
            <section className="card">
              <h2>ผลเทียบ PO ใบรับของ และใบแจ้งหนี้</h2>
              <Table rows={v.lines} rowKey={(l) => l.poLineId}
                columns={[
                  { head: 'สินค้า', cell: (l) => <ItemCell name={l.itemName} code={l.itemCode} /> },
                  { head: 'ราคาใน PO (บาท)', num: true, cell: (l) => formatPrice(l.unitPrice) },
                  { head: 'รับจริง', num: true, cell: (l) => `${formatQty(l.receivedQty)} ${l.unit}` },
                  { head: 'เรียกเก็บ', num: true, cell: (l) => <span className={Number(l.qty) > Number(l.receivedQty) ? 'over' : ''}>{formatQty(l.qty)} {l.unit}</span> },
                  { head: 'ยอดก่อน VAT (บาท)', num: true, cell: (l) => formatBaht(l.amount) },
                ]}
                foot={v.receivedAmount !== null && <tr><th colSpan={4}>มูลค่าที่รับจริง {formatBaht(v.receivedAmount)} บาท</th><td className="num">{formatBaht(v.net)}</td></tr>} />
              <p className="muted">ใบรับของ: {v.receipts.map((r, i) => <span key={r.id}>{i > 0 && ', '}<Link to={`/goods-receipts/${r.id}`}>{r.docNo}</Link>{r.kind === 'VENDOR_RETURN' && ' (คืนผู้ขาย)'} โดย {r.receivedBy}</span>)}</p>
            </section>
          )}
          {v.payments.length > 0 && (
            <section className="card">
              <h2>ใบสั่งจ่าย</h2>
              <Table rows={v.payments} rowKey={(p) => p.id}
                columns={[
                  { head: 'เลขที่', cell: (p) => <Link to={`/payments/${p.id}`}>{p.docNo}</Link> },
                  { head: 'วันที่จ่าย', cell: (p) => formatDate(p.payOn) },
                  { head: 'ยอด (บาท)', num: true, cell: (p) => formatBaht(p.amount) },
                  { head: 'สถานะ', cell: (p) => <Status value={p.status} /> },
                ]} />
            </section>
          )}
        </div>
        {v.route && <ApprovalPanel key={v.route.id} route={v.route} commentRequired />}
      </div>
    </>
  )
}
