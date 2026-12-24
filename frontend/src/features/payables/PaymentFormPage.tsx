import { useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { Empty, ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { decimalOnly, sum } from '../../lib/decimal'
import { formatBaht, formatDate, todayInBangkok } from '../../lib/format'
import { useSave } from '../../lib/useSave'
import { isPayable, useInvoices, usePayment } from './payableData'

export function PaymentFormPage() {
  const { id } = useParams()
  const existing = usePayment(id)
  const invoices = useInvoices()
  if (existing.error ?? invoices.error) return <ErrorNote error={existing.error ?? invoices.error} />
  if (!invoices.data || (id && !existing.data)) return <Loading />
  return <PaymentForm existing={existing.data} invoices={invoices.data} />
}

function PaymentForm({ existing, invoices }: { existing: Schemas['APPayment'] | undefined; invoices: Schemas['APInvoiceSummary'][] }) {
  const navigate = useNavigate()
  const [query] = useSearchParams()
  const today = todayInBangkok()
  const inThis = new Map(existing?.lines.map((l) => [l.invoiceId, l.amount]))
  // ยอดที่จ่ายได้รวมยอดที่ใบนี้จองไว้เดิม
  const payable = invoices.filter(isPayable).map((i) => ({ ...i, left: sum([i.open, inThis.get(i.id) ?? '0'], 2) })).filter((i) => Number(i.left) > 0)
  const [vendorId, setVendorId] = useState(existing?.vendorId ?? query.get('vendor') ?? '')
  const [payOn, setPayOn] = useState(existing && existing.payOn > today ? existing.payOn : today)
  const [note, setNote] = useState(existing?.note ?? '')
  const [amounts, setAmounts] = useState<Record<string, string>>(() => {
    const first = payable.find((i) => i.id === query.get('invoice'))
    return existing ? Object.fromEntries(inThis) : first ? { [first.id]: first.left } : {}
  })
  const { save, isPending, error, fields } = useSave(
    (body: Schemas['APPaymentInput'], key) =>
      existing
        ? unwrap(api.PUT('/api/v1/ap-payments/{id}', { params: { path: { id: existing.id } }, body: { ...body, version: existing.version } }))
        : unwrap(api.POST('/api/v1/ap-payments', { params: { header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`/payments/${saved.id}`),
  )
  const vendors = [...new Map(payable.map((i) => [i.vendorId, i])).values()].sort((a, b) => a.vendorName.localeCompare(b.vendorName, 'th'))
  const rows = payable.filter((i) => i.vendorId === vendorId).sort((a, b) => a.dueDate.localeCompare(b.dueDate))
  const lines = rows.flatMap((i) => (amounts[i.id] === undefined ? [] : [{ invoiceId: i.id, amount: amounts[i.id] ?? '' }]))
  const set = (id: string, amount: string | undefined) => {
    const others = Object.entries(amounts).filter(([key]) => key !== id)
    setAmounts(Object.fromEntries(amount === undefined ? others : [...others, [id, amount]]))
  }
  const onHold = vendors.find((v) => v.vendorId === vendorId)?.vendorOnHold
  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${existing.docNo}` : 'ทำใบสั่งจ่าย'} detail="แสดงเฉพาะใบแจ้งหนี้ที่ผ่าน 3-Way Match หรือปลดล็อกแล้ว" />
      {vendors.length === 0 && <Empty>ไม่มีใบแจ้งหนี้ที่พร้อมจ่าย</Empty>}
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save({ vendorId, payOn, note, lines }) }}>
        <ErrorNote error={error} />
        <div className="grid">
          <Field label="คู่ค้า" error={fields.vendorId}>
            <select value={vendorId} onChange={(e) => { setVendorId(e.target.value); setAmounts({}) }} required>
              <option value="">เลือกคู่ค้า</option>
              {vendors.map((v) => <option key={v.vendorId} value={v.vendorId}>{v.vendorName}</option>)}
            </select>
          </Field>
          <Field label="วันที่จ่าย" error={fields.payOn}><input type="date" min={today} value={payOn} onChange={(e) => setPayOn(e.target.value)} required /></Field>
          <Field label="หมายเหตุ" error={fields.note}><input value={note} onChange={(e) => setNote(e.target.value)} /></Field>
        </div>
        {onHold && <p className="note bad">คู่ค้ารายนี้ยังจ่ายเงินไม่ได้ เพราะไม่มีบัญชีธนาคารที่อนุมัติแล้ว หรือกำลังตรวจบัญชีใหม่</p>}
        {rows.length > 0 && (
          <fieldset className="wide-set">
            <legend>ใบแจ้งหนี้ที่จ่าย</legend>
            {fields.lines && <p className="field-error">{fields.lines}</p>}
            <div className="table-wrap">
              <table className="edit-table">
                <thead><tr><th>ใบแจ้งหนี้</th><th>ครบกำหนด</th><th className="num">จ่ายได้ (บาท)</th><th className="num">จ่ายครั้งนี้ (บาท)</th></tr></thead>
                <tbody>
                  {rows.map((i) => {
                    const amount = amounts[i.id]
                    const problem = fields[`lines.${lines.findIndex((l) => l.invoiceId === i.id)}.amount`]
                    return (
                      <tr key={i.id} className={problem ? 'invalid' : ''}>
                        <td>
                          <label className="check"><input type="checkbox" checked={amount !== undefined} onChange={(e) => set(i.id, e.target.checked ? i.left : undefined)} />{i.invoiceNo} <span className="muted">{i.projectCode ?? 'คลัง HQ'}</span></label>
                          {problem && <div className="field-error">{problem}</div>}
                        </td>
                        <td className={i.dueDate < today ? 'over' : ''}>{formatDate(i.dueDate)}</td>
                        <td className="num">{formatBaht(i.left)}</td>
                        <td className="num"><input inputMode="decimal" aria-label={`จ่ายครั้งนี้ ${i.invoiceNo}`} disabled={amount === undefined} value={amount ?? ''} onChange={(e) => set(i.id, decimalOnly(e.target.value))} /></td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
            <p className="strong">รวมจ่าย {formatBaht(sum(lines.map((l) => l.amount), 2))} บาท</p>
          </fieldset>
        )}
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || onHold || lines.length === 0 || !lines.every((l) => Number(l.amount) > 0)}>บันทึกฉบับร่าง</button>
          <Link className="button" to={existing ? `/payments/${existing.id}` : '/payments'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
