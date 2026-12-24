import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { Details } from '../../components/Table'
import { Empty, ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { dayNumber, dayToDate } from '../../lib/dates'
import { decimalOnly, percent, subtract } from '../../lib/decimal'
import { formatBaht, formatQty, todayInBangkok } from '../../lib/format'
import { useSave } from '../../lib/useSave'
import { BILLING_KINDS, useBilling } from './billingData'

const DEFAULT_CREDIT_DAYS = 30

export function BillingFormPage() {
  const { id } = useParams()
  const existing = useBilling(id)
  const contracts = useQuery({ queryKey: ['billable-contracts'], queryFn: () => unwrap(api.GET('/api/v1/ar-billings/contracts')) })
  if (existing.error ?? contracts.error) return <ErrorNote error={existing.error ?? contracts.error} />
  if (!contracts.data || (id && !existing.data)) return <Loading />
  return <BillingForm existing={existing.data} contracts={contracts.data} />
}

type Kind = Schemas['ARBillingInput']['kind']

function BillingForm({ existing, contracts }: { existing: Schemas['ARBilling'] | undefined; contracts: Schemas['BillableContract'][] }) {
  const navigate = useNavigate()
  const today = todayInBangkok()
  const [form, setForm] = useState<Schemas['ARBillingInput']>(() => ({
    contractId: existing?.contractId ?? '', kind: existing?.kind ?? 'PROGRESS', milestoneId: existing?.milestoneId ?? null, description: existing?.description ?? '', gross: existing?.gross ?? '',
    vatRate: existing?.vatRate ?? '7', clientReference: existing?.clientReference ?? '', documentDate: existing?.documentDate ?? today, dueDate: existing?.dueDate ?? dayToDate(dayNumber(today) + DEFAULT_CREDIT_DAYS),
  }))
  const set = (change: Partial<Schemas['ARBillingInput']>) => setForm({ ...form, ...change })
  const contract = contracts.find((c) => c.id === form.contractId)
  const { save, isPending, error, fields } = useSave(
    (body: Schemas['ARBillingInput'], key) =>
      existing
        ? unwrap(api.PUT('/api/v1/ar-billings/{id}', { params: { path: { id: existing.id } }, body: { ...body, version: existing.version } }))
        : unwrap(api.POST('/api/v1/ar-billings', { params: { header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`/billings/${saved.id}`),
  )
  const setKind = (kind: Kind) => set({ kind, milestoneId: null, ...(contract && kind === 'ADVANCE' && { description: 'เงินล่วงหน้าตามสัญญา', gross: subtract(percent(contract.value, contract.advancePct), contract.advanceBilled, 2) }),
    ...(contract && kind === 'RETENTION' && { description: 'คืนเงินประกันผลงาน', gross: contract.retentionHeld }) })
  const setMilestone = (id: string) => {
    const m = contract?.milestones.find((x) => x.id === id)
    set(m ? { milestoneId: m.id, description: `งวดที่ ${m.seq} ${m.description}`, gross: subtract(m.amount, m.billed, 2) } : { milestoneId: null })
  }
  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${existing.docNo}` : 'วางบิลลูกค้า'} detail="ระบบหักเงินล่วงหน้าและเงินประกันผลงานตามสัญญาให้หลังบันทึก" />
      {contracts.length === 0 && <Empty>ยังไม่มีสัญญาลูกค้าที่อนุมัติแล้ว</Empty>}
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save(form) }}>
        <ErrorNote error={error} />
        <div className="grid">
          <Field label="สัญญา" error={fields.contractId}>
            <select value={form.contractId} onChange={(e) => set({ contractId: e.target.value, milestoneId: null, gross: '' })} disabled={!!existing} required>
              <option value="">เลือกสัญญา</option>
              {contracts.map((c) => <option key={c.id} value={c.id}>{c.contractNo} {c.clientName} ({c.projectCode})</option>)}
            </select>
          </Field>
          <Field label="ประเภท" error={fields.kind}>
            <select value={form.kind} disabled={!contract} onChange={(e) => setKind(e.target.value as Kind)}>
              {(Object.keys(BILLING_KINDS) as Kind[]).map((k) => <option key={k} value={k}>{BILLING_KINDS[k]}</option>)}
            </select>
          </Field>
          {form.kind === 'PROGRESS' && (
            <Field label="งวดตามสัญญา" error={fields.milestoneId}>
              <select value={form.milestoneId ?? ''} disabled={!contract} onChange={(e) => setMilestone(e.target.value)}>
                <option value="">ไม่ระบุงวด</option>
                {contract?.milestones.map((m) => <option key={m.id} value={m.id}>{`งวดที่ ${m.seq} ${m.description} (เหลือ ${formatBaht(subtract(m.amount, m.billed, 2))})`}</option>)}
              </select>
            </Field>
          )}
        </div>
        {contract && (
          <Details items={[
            ['มูลค่าสัญญารวม VO (บาท)', formatBaht(contract.value)], ['วางบิลงานแล้ว (บาท)', formatBaht(contract.progress)], ['วางบิลงานได้อีก (บาท)', <b>{formatBaht(subtract(contract.value, contract.progress, 2))}</b>],
            [`เงินล่วงหน้า ${formatQty(contract.advancePct)}% ที่ยังหักไม่หมด (บาท)`, formatBaht(contract.advanceLeft)], [`เงินประกัน ${formatQty(contract.retentionPct)}% ที่ลูกค้าหักไว้ (บาท)`, formatBaht(contract.retentionHeld)],
          ]} />
        )}
        <Field label="รายละเอียดที่แสดงในบิล" error={fields.description}><input value={form.description} onChange={(e) => set({ description: e.target.value })} required /></Field>
        <div className="grid">
          <Field label="มูลค่างานก่อนหักและก่อน VAT (บาท)" error={fields.gross}><input inputMode="decimal" value={form.gross} onChange={(e) => set({ gross: decimalOnly(e.target.value) })} required /></Field>
          <Field label="อัตรา VAT (%)" error={fields.vatRate}><input inputMode="decimal" value={form.vatRate} onChange={(e) => set({ vatRate: decimalOnly(e.target.value) })} required /></Field>
          {form.kind === 'PROGRESS' && <Field label="เลขที่ใบรับรองผลงานจากลูกค้า" error={fields.clientReference} hint="บันทึกร่างก่อนได้ แต่ต้องมีก่อนส่งอนุมัติ"><input value={form.clientReference} onChange={(e) => set({ clientReference: e.target.value })} /></Field>}
          <Field label="วันที่วางบิล" error={fields.documentDate}><input type="date" max={today} value={form.documentDate} onChange={(e) => set({ documentDate: e.target.value })} required /></Field>
          <Field label="ครบกำหนดชำระ" error={fields.dueDate}><input type="date" min={form.documentDate} value={form.dueDate} onChange={(e) => set({ dueDate: e.target.value })} required /></Field>
        </div>
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !contract || !(Number(form.gross) > 0) || !form.description.trim() || !form.vatRate}>บันทึกฉบับร่าง</button>
          <Link className="button" to={existing ? `/billings/${existing.id}` : '/billings'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
