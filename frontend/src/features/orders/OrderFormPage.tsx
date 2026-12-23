import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { isQty } from '../../components/ItemLines'
import { ItemCell } from '../../components/Table'
import { Empty, ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { decimalOnly, multiply, sum } from '../../lib/decimal'
import { formatBaht, formatQty } from '../../lib/format'
import { useSave } from '../../lib/useSave'
import { orderNo, useOrder, useOrderable } from './orderData'

interface Source {
  prId: string
  prDocNo: string
  lines: DraftLine[]
}

interface DraftLine {
  prLineId: string
  itemCode: string
  itemName: string
  unit: string
  limit: string
  qty: string
  unitPrice: string
}

/** ใช้ทั้งสร้าง แก้ฉบับร่าง และแก้ PO ที่อนุมัติแล้ว (amend) */
export function OrderFormPage({ amend = false }: { amend?: boolean }) {
  const { id } = useParams()
  const [query] = useSearchParams()
  const existing = useOrder(id)
  const orderable = useOrderable(true)
  if (existing.error ?? orderable.error) return <ErrorNote error={existing.error ?? orderable.error} />
  if (!orderable.data || (id && !existing.data)) return <Loading />

  const o = existing.data
  const pr = orderable.data.find((r) => r.prId === (o?.prId ?? query.get('pr')))
  if (!o && !pr) {
    return <><PageHeader title="ออกใบสั่งซื้อ" /><Empty>ใบขอซื้อนี้ออก PO ครบแล้วหรือยังไม่ได้รับอนุมัติ <Link to="/purchase-orders">เลือกจากรายการที่รอ</Link></Empty></>
  }
  // บรรทัดของใบขอซื้อที่ยังไม่อยู่ใน PO เพิ่มกลับเข้ามาได้ โดยเริ่มจากจำนวนว่าง
  const rest = pr?.lines.filter((l) => !o?.lines.some((x) => x.prLineId === l.prLineId)) ?? []
  const lines: DraftLine[] = [
    ...(o?.lines.map((l) => {
      const free = pr?.lines.find((x) => x.prLineId === l.prLineId)?.remaining ?? '0'
      return { prLineId: l.prLineId, itemCode: l.itemCode, itemName: l.itemName, unit: l.unit, limit: sum([l.qty, free], 4), qty: l.qty, unitPrice: l.unitPrice ?? '' }
    }) ?? []),
    ...rest.map((l) => ({ prLineId: l.prLineId, itemCode: l.itemCode, itemName: l.itemName, unit: l.unit, limit: l.remaining, qty: o ? '' : l.remaining, unitPrice: '' })),
  ]
  return <OrderForm key={id ?? pr?.prId} existing={o} amend={amend} source={{ prId: o?.prId ?? pr?.prId ?? '', prDocNo: o?.prDocNo ?? pr?.docNo ?? '', lines }} />
}

interface DraftQuotation {
  key: string
  vendorId: string
  total: string
  validUntil: string
}

const newQuotation = (): DraftQuotation => ({ key: crypto.randomUUID(), vendorId: '', total: '', validUntil: '' })

function OrderForm({ existing, amend, source }: { existing: Schemas['Order'] | undefined; amend: boolean; source: Source }) {
  const navigate = useNavigate()
  const [vendorId, setVendorId] = useState(existing?.vendorId ?? '')
  const [paymentTerms, setPaymentTerms] = useState(existing?.paymentTerms ?? '')
  const [deliveryDate, setDeliveryDate] = useState(existing?.deliveryDate ?? '')
  const [vatRate, setVatRate] = useState(existing && Number(existing.vat) === 0 ? 0 : 7)
  const [singleSource, setSingleSource] = useState(existing?.singleSource ?? false)
  const [singleSourceReason, setSingleSourceReason] = useState(existing?.singleSourceReason ?? '')
  const [lines, setLines] = useState(source.lines)
  const [quotations, setQuotations] = useState<DraftQuotation[]>(() =>
    existing?.quotations.length ? existing.quotations.map((q) => ({ key: q.vendorId, vendorId: q.vendorId, total: q.total, validUntil: q.validUntil ?? '' })) : [newQuotation()])
  const [reason, setReason] = useState('')

  const vendors = useQuery({ queryKey: ['vendors'], queryFn: () => unwrap(api.GET('/api/v1/vendors')) })
  const sellers = vendors.data?.filter((v) => v.vendorType !== 'SUBCONTRACTOR' && (v.status === 'ACTIVE' || v.status === 'ON_HOLD_BANK')) ?? []
  const used = lines.filter((l) => l.qty !== '')
  const total = sum(used.map((l) => multiply(l.qty, l.unitPrice, 2)), 2)

  const { save, isPending, error, fields } = useSave(
    (body: Schemas['OrderInput'], key) => {
      if (!existing) return unwrap(api.POST('/api/v1/purchase-orders', { params: { header: { 'Idempotency-Key': key } }, body }))
      const request = { params: { path: { id: existing.id } }, body: { ...body, version: existing.version } }
      return amend ? unwrap(api.POST('/api/v1/purchase-orders/{id}/amend', request)) : unwrap(api.PUT('/api/v1/purchase-orders/{id}', request))
    },
    (saved) => void navigate(`/purchase-orders/${saved.id}`),
  )
  const setLine = (prLineId: string, change: Partial<DraftLine>) => setLines(lines.map((l) => (l.prLineId === prLineId ? { ...l, ...change } : l)))
  const setQuotation = (key: string, change: Partial<DraftQuotation>) => setQuotations(quotations.map((q) => (q.key === key ? { ...q, ...change } : q)))
  const ready = vendorId && deliveryDate && used.length > 0 && used.every((l) => isQty(l.qty) && Number(l.unitPrice) > 0) &&
    (singleSource ? singleSourceReason.trim() : quotations.every((q) => q.vendorId && Number(q.total) > 0)) && (!amend || reason.trim())

  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${orderNo(existing)}` : 'ออกใบสั่งซื้อ'}
        detail={amend ? 'บันทึกแล้วระบบส่งอนุมัติใหม่ทั้งหมด ระหว่างรออนุมัติจะรับของตาม PO นี้ไม่ได้' : `จากใบขอซื้อ ${source.prDocNo}`} />
      <form className="card form" noValidate onSubmit={(e) => {
        e.preventDefault()
        save({
          prId: source.prId, vendorId, paymentTerms, deliveryDate, vatRate, singleSource, singleSourceReason,
          lines: used.map(({ prLineId, qty, unitPrice }) => ({ prLineId, qty, unitPrice })),
          quotations: singleSource ? [] : quotations.map((q) => ({ vendorId: q.vendorId, total: q.total, validUntil: q.validUntil || null })),
          ...(amend && { reason }),
        })
      }}>
        <ErrorNote error={vendors.error ?? error} />
        {amend && <Field label="เหตุผลที่แก้ไข" error={fields.reason}><input value={reason} onChange={(e) => setReason(e.target.value)} required /></Field>}
        <div className="grid">
          <Field label="คู่ค้าที่สั่งซื้อ" error={fields.vendorId}>
            <select value={vendorId} onChange={(e) => {
              const v = sellers.find((x) => x.id === e.target.value)
              setVendorId(e.target.value)
              if (v && !paymentTerms) setPaymentTerms(`เครดิต ${v.creditDays} วัน`)
            }} required>
              <option value="">เลือกคู่ค้า</option>
              {sellers.map((v) => <option key={v.id} value={v.id}>{v.code} {v.name}</option>)}
            </select>
          </Field>
          <Field label="กำหนดส่งของ" error={fields.deliveryDate}><input type="date" value={deliveryDate} onChange={(e) => setDeliveryDate(e.target.value)} required /></Field>
          <Field label="เงื่อนไขชำระเงิน" error={fields.paymentTerms}><input value={paymentTerms} onChange={(e) => setPaymentTerms(e.target.value)} required /></Field>
          <Field label="VAT" error={fields.vatRate}>
            <select value={vatRate} onChange={(e) => setVatRate(Number(e.target.value))}><option value={7}>7%</option><option value={0}>ไม่มี VAT</option></select>
          </Field>
        </div>

        <fieldset className="wide-set">
          <legend>รายการที่สั่ง</legend>
          {fields.lines && <p className="field-error">{fields.lines}</p>}
          <div className="table-wrap">
            <table className="edit-table">
              <thead><tr><th>รายการ</th><th className="num">สั่งได้</th><th className="num">จำนวน</th><th className="num">ราคาต่อหน่วย (บาท)</th><th className="num">รวม (บาท)</th></tr></thead>
              <tbody>
                {lines.map((l) => {
                  const i = used.indexOf(l)
                  const problem = i >= 0 ? (fields[`lines.${i}.qty`] ?? fields[`lines.${i}.unitPrice`]) : undefined
                  return (
                    <tr key={l.prLineId} className={problem ? 'invalid' : ''}>
                      <td><ItemCell name={l.itemName} code={l.itemCode} />{problem && <div className="field-error">{problem}</div>}</td>
                      <td className="num">{formatQty(l.limit)} {l.unit}</td>
                      <td className="num"><input aria-label={`จำนวน ${l.itemName}`} inputMode="decimal" value={l.qty} onChange={(e) => setLine(l.prLineId, { qty: decimalOnly(e.target.value) })} /></td>
                      <td className="num"><input aria-label={`ราคาต่อหน่วย ${l.itemName}`} inputMode="decimal" value={l.unitPrice} onChange={(e) => setLine(l.prLineId, { unitPrice: decimalOnly(e.target.value) })} /></td>
                      <td className="num">{formatBaht(multiply(l.qty, l.unitPrice, 2))}</td>
                    </tr>
                  )
                })}
              </tbody>
              <tfoot><tr><th colSpan={4}>รวม ไม่รวม VAT</th><td className="num">{formatBaht(total)}</td></tr></tfoot>
            </table>
          </div>
          <p className="muted">เว้นจำนวนว่างไว้ถ้ายังไม่สั่งรายการนั้นในใบนี้</p>
        </fieldset>

        <fieldset className="wide-set">
          <legend>เทียบราคา</legend>
          <label className="check"><input type="checkbox" checked={singleSource} onChange={(e) => setSingleSource(e.target.checked)} />สั่งซื้อโดยไม่มีคู่เทียบ (ใช้เส้นทาง TOA #4)</label>
          {singleSource ? (
            <Field label="เหตุผลที่ไม่มีคู่เทียบ" error={fields.singleSourceReason}><input value={singleSourceReason} onChange={(e) => setSingleSourceReason(e.target.value)} required /></Field>
          ) : (
            <>
              {fields.quotations && <p className="field-error">{fields.quotations}</p>}
              {quotations.map((q, i) => (
                <div className="row-fields" key={q.key}>
                  <Field label={`คู่เทียบที่ ${i + 1}`} error={fields[`quotations.${i}.vendorId`]}>
                    <select value={q.vendorId} onChange={(e) => setQuotation(q.key, { vendorId: e.target.value })}>
                      <option value="">เลือกคู่ค้า</option>
                      {sellers.filter((v) => v.id !== vendorId).map((v) => <option key={v.id} value={v.id}>{v.code} {v.name}</option>)}
                    </select>
                  </Field>
                  <Field label="ราคารวม ไม่รวม VAT (บาท)" error={fields[`quotations.${i}.total`]}><input inputMode="decimal" value={q.total} onChange={(e) => setQuotation(q.key, { total: decimalOnly(e.target.value) })} /></Field>
                  <Field label="ยืนราคาถึง (ถ้ามี)" error={fields[`quotations.${i}.validUntil`]}><input type="date" value={q.validUntil} onChange={(e) => setQuotation(q.key, { validUntil: e.target.value })} /></Field>
                  <button type="button" disabled={quotations.length === 1} onClick={() => setQuotations(quotations.filter((x) => x.key !== q.key))} aria-label={`ลบคู่เทียบที่ ${i + 1}`}>ลบ</button>
                </div>
              ))}
              <button type="button" className="fit" onClick={() => setQuotations([...quotations, newQuotation()])}>เพิ่มคู่เทียบ</button>
            </>
          )}
        </fieldset>

        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !ready}>{amend ? 'บันทึกและส่งอนุมัติใหม่' : 'บันทึกฉบับร่าง'}</button>
          <Link className="button" to={existing ? `/purchase-orders/${existing.id}` : '/purchase-orders'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
