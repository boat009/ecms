import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { Empty, ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { dayNumber, dayToDate } from '../../lib/dates'
import { decimalOnly, percent, subtract, sum } from '../../lib/decimal'
import { formatBaht, formatDate, formatQty, todayInBangkok } from '../../lib/format'
import { useSave } from '../../lib/useSave'

type Order = Schemas['MatchableOrder']

export function PayableFormPage() {
  const orders = useQuery({ queryKey: ['matchable-orders'], queryFn: () => unwrap(api.GET('/api/v1/ap-invoices/matchable-orders')) })
  if (orders.error) return <ErrorNote error={orders.error} />
  if (!orders.data) return <Loading />
  if (orders.data.length === 0) return <><PageHeader title="บันทึกใบแจ้งหนี้" /><Empty>ไม่มี PO ที่รับของแล้วและยังไม่ได้ตั้งหนี้</Empty></>
  return <PayableForm orders={orders.data} />
}

/** รวมยอดรับของทุกใบที่เลือกต่อบรรทัด PO ใบคืนผู้ขายมียอดติดลบ */
function receivedLines(order: Order | undefined, chosen: string[]) {
  const lines = (order?.receipts ?? []).filter((r) => chosen.includes(r.id)).flatMap((r) => r.lines)
  return [...Map.groupBy(lines, (l) => l.poLineId).values()].flatMap(([first, ...rest]) =>
    first ? [{ ...first, qty: sum([first, ...rest].map((l) => l.qty), 4), value: sum([first, ...rest].map((l) => l.value), 2) }] : [])
}

function PayableForm({ orders }: { orders: Order[] }) {
  const navigate = useNavigate()
  const today = todayInBangkok()
  const [poId, setPoId] = useState('')
  const [chosen, setChosen] = useState<string[]>([])
  const [invoiceNo, setInvoiceNo] = useState('')
  const [documentDate, setDocumentDate] = useState(today)
  const [dueDate, setDueDate] = useState(today)
  const [amounts, setAmounts] = useState<Record<string, { qty: string; amount: string }>>({})
  const [vat, setVat] = useState('')
  const [wht, setWht] = useState('')
  const order = orders.find((o) => o.id === poId)
  const lines = receivedLines(order, chosen)
  const typed = (id: string) => amounts[id] ?? { qty: '', amount: '' }
  const net = sum(lines.map((l) => typed(l.poLineId).amount), 2)
  const difference = subtract(net, sum(lines.map((l) => l.value), 2), 2)
  const complete = lines.length > 0 && lines.every((l) => typed(l.poLineId).qty && typed(l.poLineId).amount)
  const dueFrom = (date: string, o = order) => { if (o && date) setDueDate(dayToDate(dayNumber(date) + o.creditDays)) }
  const { save, isPending, error, fields } = useSave(
    (body: Schemas['APInvoiceInput'], key) => unwrap(api.POST('/api/v1/ap-invoices', { params: { header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`/payables/${saved.id}`),
  )
  return (
    <>
      <PageHeader title="บันทึกใบแจ้งหนี้" detail="กรอกตัวเลขตามใบแจ้งหนี้ของผู้ขาย ระบบเทียบกับ PO และใบรับของให้เมื่อบันทึก" />
      <form className="card form" noValidate onSubmit={(e) => {
        e.preventDefault()
        save({ poId, invoiceNo, documentDate, dueDate, receiptIds: chosen, lines: lines.map((l) => ({ poLineId: l.poLineId, ...typed(l.poLineId) })), vat: vat || '0', wht: wht || '0' })
      }}>
        <ErrorNote error={error} />
        <div className="grid">
          <Field label="ใบสั่งซื้อ" error={fields.poId}>
            <select value={poId} required onChange={(e) => {
              const next = orders.find((o) => o.id === e.target.value)
              setPoId(e.target.value); setChosen(next?.receipts.filter((r) => !r.mine).map((r) => r.id) ?? []); setAmounts({}); dueFrom(documentDate, next)
            }}>
              <option value="">เลือก PO</option>
              {orders.map((o) => <option key={o.id} value={o.id}>{o.docNo} {o.vendorName} ({o.projectCode ?? 'คลัง HQ'})</option>)}
            </select>
          </Field>
          <Field label="เลขที่ใบแจ้งหนี้ของผู้ขาย" error={fields.invoiceNo}><input value={invoiceNo} onChange={(e) => setInvoiceNo(e.target.value)} required /></Field>
          <Field label="วันที่ใบแจ้งหนี้" error={fields.documentDate}><input type="date" max={today} value={documentDate} onChange={(e) => { setDocumentDate(e.target.value); dueFrom(e.target.value) }} required /></Field>
          <Field label="ครบกำหนดจ่าย" error={fields.dueDate} {...(order && { hint: `เครดิต ${order.creditDays} วัน` })}><input type="date" min={documentDate} value={dueDate} onChange={(e) => setDueDate(e.target.value)} required /></Field>
        </div>
        {order && (
          <fieldset>
            <legend>ใบรับของที่ใบแจ้งหนี้นี้ครอบคลุม</legend>
            {fields.receiptIds && <p className="field-error">{fields.receiptIds}</p>}
            {order.receipts.map((r) => (
              <label className="check" key={r.id}>
                <input type="checkbox" checked={chosen.includes(r.id)} disabled={r.mine} onChange={(e) => setChosen(e.target.checked ? [...chosen, r.id] : chosen.filter((id) => id !== r.id))} />
                <span>{r.docNo} {r.kind === 'VENDOR_RETURN' && 'คืนผู้ขาย '}วันที่ {formatDate(r.documentDate)} <span className="muted">{r.mine ? 'คุณเป็นผู้รับของ จึงตั้งหนี้ใบนี้ไม่ได้' : `ผู้รับ ${r.receivedBy}`}</span></span>
              </label>
            ))}
          </fieldset>
        )}
        {lines.length > 0 && (
          <fieldset className="wide-set">
            <legend>รายการในใบแจ้งหนี้</legend>
            {fields.lines && <p className="field-error">{fields.lines}</p>}
            <div className="table-wrap">
              <table className="edit-table">
                <thead><tr><th>สินค้า</th><th className="num">รับจริง</th><th className="num">มูลค่าที่รับ (บาท)</th><th className="num">จำนวนที่เรียกเก็บ</th><th className="num">ยอดก่อน VAT (บาท)</th></tr></thead>
                <tbody>
                  {lines.map((l, i) => {
                    const problems = [fields[`lines.${i}.qty`], fields[`lines.${i}.amount`], fields[`lines.${i}.poLineId`]].filter(Boolean)
                    const change = (value: Partial<{ qty: string; amount: string }>) => setAmounts({ ...amounts, [l.poLineId]: { ...typed(l.poLineId), ...value } })
                    return (
                      <tr key={l.poLineId} className={problems.length ? 'invalid' : ''}>
                        <td>{l.itemName}<div className="muted">{l.itemCode}</div>{problems.length > 0 && <div className="field-error">{problems.join(' · ')}</div>}</td>
                        <td className="num">{formatQty(l.qty)} {l.unit}</td>
                        <td className="num">{formatBaht(l.value)}</td>
                        <td className="num"><input inputMode="decimal" aria-label={`จำนวนที่เรียกเก็บ ${l.itemName}`} value={typed(l.poLineId).qty} onChange={(e) => change({ qty: decimalOnly(e.target.value) })} /></td>
                        <td className="num"><input inputMode="decimal" aria-label={`ยอดก่อน VAT ${l.itemName}`} value={typed(l.poLineId).amount} onChange={(e) => change({ amount: decimalOnly(e.target.value) })} /></td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
            {complete && <p className={Number(difference) === 0 ? 'muted' : 'over'}>{Number(difference) === 0 ? 'ยอดก่อน VAT ตรงกับมูลค่าที่รับ' : `ยอดก่อน VAT ต่างจากมูลค่าที่รับ ${formatBaht(difference)} บาท`}</p>}
          </fieldset>
        )}
        {lines.length > 0 && (
          <div className="grid">
            <Field label="VAT ตามใบแจ้งหนี้ (บาท)" error={fields.vat} hint={`อัตรา ${formatQty(order?.vatRate ?? '0')}% ของยอดก่อน VAT คือ ${formatBaht(percent(net, order?.vatRate ?? '0'))} บาท`}><input inputMode="decimal" value={vat} onChange={(e) => setVat(decimalOnly(e.target.value))} /></Field>
            <Field label="ภาษีหัก ณ ที่จ่าย (บาท)" error={fields.wht}><input inputMode="decimal" value={wht} onChange={(e) => setWht(decimalOnly(e.target.value))} /></Field>
            <p className="strong">ยอดจ่ายสุทธิ {formatBaht(subtract(sum([net, vat], 2), wht || '0', 2))} บาท</p>
          </div>
        )}
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !complete || !invoiceNo.trim()}>บันทึกและตรวจ 3-Way Match</button>
          <Link className="button" to="/payables">ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
