import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { hasRole, isSiteStaff, useMe } from '../../app/auth'
import { isQty } from '../../components/ItemLines'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { decimalOnly } from '../../lib/decimal'
import { formatBaht, formatQty, todayInBangkok } from '../../lib/format'
import { useStock, useWarehouses, warehouseLabel } from '../../lib/useItems'
import { useSave } from '../../lib/useSave'
import { useAdjustment } from './adjustmentData'

type Kind = Schemas['AdjustmentInput']['kind']

export function AdjustmentFormPage() {
  const { id } = useParams()
  const [query] = useSearchParams()
  const existing = useAdjustment(id)
  const discrepancyId = existing.data?.discrepancyId ?? query.get('discrepancy')
  const missing = useQuery({ queryKey: ['discrepancies'], queryFn: () => unwrap(api.GET('/api/v1/transfers/discrepancies')), enabled: !!discrepancyId })
  if (existing.error ?? missing.error) return <ErrorNote error={existing.error ?? missing.error} />
  if ((id && !existing.data) || (discrepancyId && !missing.data)) return <Loading />
  return <AdjustmentForm existing={existing.data} discrepancy={missing.data?.find((d) => d.id === discrepancyId)} />
}

const inputKind = (kind: Schemas['AdjustmentKind']): Kind => (kind === 'WRITE_DOWN' || kind === 'WRITE_DOWN_REVERSAL' ? kind : 'WRITE_OFF')

function AdjustmentForm({ existing, discrepancy }: { existing: Schemas['Adjustment'] | undefined; discrepancy: Schemas['Discrepancy'] | undefined }) {
  const me = useMe()
  const navigate = useNavigate()
  const [query] = useSearchParams()
  const [kind, setKind] = useState<Kind>(existing ? inputKind(existing.kind) : query.get('kind') === 'WRITE_DOWN' ? 'WRITE_DOWN' : 'WRITE_OFF')
  const [chosen, setChosen] = useState(existing?.warehouseId ?? query.get('warehouse') ?? '')
  const [itemId, setItemId] = useState(existing?.itemId ?? query.get('item') ?? '')
  const [wbsId, setWbsId] = useState(existing?.wbsId ?? '')
  const [qty, setQty] = useState(existing?.qty ?? query.get('qty') ?? '')
  const [amount, setAmount] = useState(existing?.amount ?? '')
  const [reason, setReason] = useState(existing?.reason ?? '')
  const [documentDate, setDocumentDate] = useState(existing?.documentDate ?? todayInBangkok())
  const countId = existing?.countId ?? query.get('count')

  const writeOff = kind === 'WRITE_OFF'
  const warehouses = useWarehouses()
  const mine = warehouses.data?.filter((w) => (w.kind === 'HQ' ? !writeOff || hasRole(me, 'WAREHOUSE_OFFICER') : w.kind === 'SITE' && writeOff && isSiteStaff(me))) ?? []
  const warehouseId = chosen || (mine.length === 1 ? (mine[0]?.id ?? '') : '')
  const stock = useStock(warehouseId, !!warehouseId && !discrepancy)
  const places = stock.data?.filter((s) => s.itemId === itemId) ?? []
  const items = [...new Map(stock.data?.map((s) => [s.itemId, s])).values()]
  const wbsChoices = places.filter((s) => s.wbsId)
  const row = wbsChoices.length > 1 ? wbsChoices.find((s) => s.wbsId === wbsId) : places[0]

  const { save, isPending, error, fields } = useSave(
    (body: Schemas['AdjustmentInput'], key) =>
      existing
        ? unwrap(api.PUT('/api/v1/stock-adjustments/{id}', { params: { path: { id: existing.id } }, body: { ...body, version: existing.version } }))
        : unwrap(api.POST('/api/v1/stock-adjustments', { params: { header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`/stock-adjustments/${saved.id}`),
  )
  const ready = reason.trim() && (discrepancy || (itemId && row && (writeOff ? isQty(qty) : Number(amount) > 0)))
  const body = (): Schemas['AdjustmentInput'] => {
    if (discrepancy) return { kind, discrepancyId: discrepancy.id, reason, documentDate }
    const target = { kind, warehouseId, itemId, reason, documentDate }
    return writeOff ? { ...target, wbsId: row?.wbsId ?? null, qty, countId } : { ...target, amount }
  }

  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${existing.docNo}` : writeOff ? 'ทำใบตัดสูญหาย' : 'ตั้งหรือกลับค่าเผื่อ'}
        detail={writeOff ? 'ระบบตีมูลค่าด้วยต้นทุนเฉลี่ย และตัดของออกเมื่ออนุมัติครบ' : 'ค่าเผื่อลดมูลค่าทางบัญชีของสต็อกคลัง HQ จำนวนของไม่เปลี่ยน'} />
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save(body()) }}>
        <ErrorNote error={warehouses.error ?? stock.error ?? error} />
        {discrepancy ? (
          <p className="note warn">ของขาดจาก {discrepancy.docNo}: {discrepancy.itemName} {formatQty(discrepancy.missingQty)} {discrepancy.unit}{discrepancy.value && ` มูลค่า ${formatBaht(discrepancy.value)} บาท`}</p>
        ) : (
          <div className="grid">
            {!writeOff && (
              <Field label="รายการ">
                <select value={kind} disabled={!!existing} onChange={(e) => setKind(e.target.value as Kind)}><option value="WRITE_DOWN">ตั้งค่าเผื่อเพิ่ม</option><option value="WRITE_DOWN_REVERSAL">กลับรายการค่าเผื่อ</option></select>
              </Field>
            )}
            <Field label="คลัง" error={fields.warehouseId}>
              <select value={warehouseId} onChange={(e) => { setChosen(e.target.value); setItemId(''); setWbsId('') }} required>
                <option value="">เลือกคลัง</option>
                {mine.map((w) => <option key={w.id} value={w.id}>{warehouseLabel(w)}</option>)}
              </select>
            </Field>
            <Field label="สินค้า" error={fields.itemId}>
              <select value={itemId} disabled={!warehouseId} onChange={(e) => { setItemId(e.target.value); setWbsId('') }} required>
                <option value="">{warehouseId ? 'เลือกสินค้า' : 'เลือกคลังก่อน'}</option>
                {items.map((s) => <option key={s.itemId} value={s.itemId}>{s.itemCode} {s.itemName}</option>)}
              </select>
            </Field>
            {wbsChoices.length > 0 && (
              <Field label="WBS ที่ของสูญหาย" error={fields.wbsId}>
                <select value={row?.wbsId ?? ''} onChange={(e) => setWbsId(e.target.value)} required>
                  <option value="">เลือก WBS</option>
                  {wbsChoices.map((s) => <option key={s.wbsId} value={s.wbsId ?? ''}>{s.wbsCode} {s.wbsName}{s.available && ` (พร้อมตัด ${formatQty(s.available)})`}</option>)}
                </select>
              </Field>
            )}
            {writeOff
              ? <Field label={row ? `จำนวนที่สูญหาย (${row.unit})${row.available ? ` ไม่เกิน ${formatQty(row.available)}` : ''}` : 'จำนวนที่สูญหาย'} error={fields.qty}><input inputMode="decimal" value={qty} onChange={(e) => setQty(decimalOnly(e.target.value))} required /></Field>
              : <Field label="จำนวนเงิน (บาท)" error={fields.amount}><input inputMode="decimal" value={amount} onChange={(e) => setAmount(decimalOnly(e.target.value))} required /></Field>}
          </div>
        )}
        <div className="grid">
          <Field label="วันที่เอกสาร" error={fields.documentDate}><input type="date" max={todayInBangkok()} value={documentDate} onChange={(e) => setDocumentDate(e.target.value)} required /></Field>
          <Field label="เหตุผล" error={fields.reason}><input value={reason} onChange={(e) => setReason(e.target.value)} required /></Field>
        </div>
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !ready}>บันทึกฉบับร่าง</button>
          <Link className="button" to={existing ? `/stock-adjustments/${existing.id}` : '/stock-adjustments'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
