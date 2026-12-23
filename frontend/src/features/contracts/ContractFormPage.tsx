import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { decimalOnly, digitsOnly, sum } from '../../lib/decimal'
import { formatQty } from '../../lib/format'
import { useSave } from '../../lib/useSave'
import { useProjects } from '../projects/useProjects'
import { GUARANTEE_KINDS, useContract } from './contractData'

type Keyed<T> = T & { key: string }

const keyed = <T,>(row: T): Keyed<T> => ({ ...row, key: crypto.randomUUID() })
const newMilestone = () => keyed<Schemas['Milestone']>({ description: '', pct: '', dueDate: null })
const newGuarantee = () => keyed<Schemas['Guarantee']>({ kind: 'PERFORMANCE', bankName: '', referenceNo: '', amount: '', expiresOn: '' })
const replace = <T,>(rows: Keyed<T>[], key: string, change: Partial<T>) => rows.map((r) => (r.key === key ? { ...r, ...change } : r))

export function ContractFormPage() {
  const { id } = useParams()
  const existing = useContract(id)
  if (existing.error) return <ErrorNote error={existing.error} />
  if (id && !existing.data) return <Loading />
  return <ContractForm key={id ?? 'new'} existing={existing.data} />
}

function ContractForm({ existing }: { existing: Schemas['Contract'] | undefined }) {
  const navigate = useNavigate()
  const projects = useProjects()
  const [head, setHead] = useState({
    projectId: existing?.projectId ?? '', contractNo: existing?.contractNo ?? '', clientTaxId: existing?.clientTaxId ?? '', originalValue: existing?.originalValue ?? '',
    advancePct: existing?.advancePct ?? '0', retentionPct: existing?.retentionPct ?? '5', deliveryDate: existing?.deliveryDate ?? '',
  })
  const [milestones, setMilestones] = useState(() => existing?.milestones.map(keyed) ?? [newMilestone()])
  const [guarantees, setGuarantees] = useState(() => existing?.guarantees.map(keyed) ?? [])
  const set = (change: Partial<typeof head>) => setHead({ ...head, ...change })
  const { save, isPending, error, fields } = useSave(
    (input: Schemas['ContractInput'], key) =>
      existing
        ? unwrap(api.PUT('/api/v1/contracts/{id}', { params: { path: { id: existing.id } }, body: { ...input, version: existing.version } }))
        : unwrap(api.POST('/api/v1/contracts', { params: { header: { 'Idempotency-Key': key } }, body: input })),
    (saved) => void navigate(`/contracts/${saved.id}`),
  )
  const onSubmit = () => save({
    ...head,
    milestones: milestones.map(({ description, pct, dueDate }) => ({ description, pct, dueDate })),
    guarantees: guarantees.map(({ kind, bankName, referenceNo, amount, expiresOn }) => ({ kind, bankName, referenceNo, amount, expiresOn })),
  })
  const total = sum(milestones.map((m) => m.pct), 4)
  const complete = [head.originalValue, head.advancePct, head.retentionPct, ...milestones.map((m) => m.pct), ...guarantees.map((g) => g.amount)].every((v) => /^\d+(\.\d+)?$/.test(v))

  return (
    <>
      <PageHeader title={existing ? `แก้ไขสัญญา ${existing.contractNo}` : 'บันทึกสัญญาลูกค้า'} detail="หนึ่งโครงการมีสัญญาหลักได้หนึ่งฉบับ" />
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); onSubmit() }}>
        <ErrorNote error={projects.error ?? error} withFields />
        <div className="grid">
          <Field label="โครงการ" error={fields.projectId}>
            <select value={head.projectId} onChange={(e) => set({ projectId: e.target.value })} disabled={!!existing}>
              <option value="">เลือกโครงการ</option>
              {projects.data?.map((p) => <option key={p.id} value={p.id}>{p.code} {p.name}</option>)}
            </select>
          </Field>
          <Field label="เลขที่สัญญา" error={fields.contractNo}><input value={head.contractNo} onChange={(e) => set({ contractNo: e.target.value })} /></Field>
          <Field label="เลขผู้เสียภาษีของลูกค้า" error={fields.clientTaxId} hint="เว้นว่างได้">
            <input inputMode="numeric" value={head.clientTaxId} onChange={(e) => set({ clientTaxId: digitsOnly(e.target.value) })} />
          </Field>
          <Field label="มูลค่าสัญญา (บาท ไม่รวม VAT)" error={fields.originalValue}>
            <input inputMode="decimal" value={head.originalValue} onChange={(e) => set({ originalValue: decimalOnly(e.target.value) })} />
          </Field>
          <Field label="เงินล่วงหน้า (%)" error={fields.advancePct}><input inputMode="decimal" value={head.advancePct} onChange={(e) => set({ advancePct: decimalOnly(e.target.value) })} /></Field>
          <Field label="หักประกันผลงาน (%)" error={fields.retentionPct}><input inputMode="decimal" value={head.retentionPct} onChange={(e) => set({ retentionPct: decimalOnly(e.target.value) })} /></Field>
          <Field label="วันส่งมอบตามสัญญา" error={fields.deliveryDate}><input type="date" value={head.deliveryDate} onChange={(e) => set({ deliveryDate: e.target.value })} /></Field>
        </div>

        <fieldset>
          <legend>งวดชำระเงิน</legend>
          {milestones.map((m, i) => (
            <div className="row-fields" key={m.key}>
              <Field label={`งวดที่ ${i + 1} งานที่ต้องแล้วเสร็จ`} error={fields[`milestones.${i}.description`]}>
                <input value={m.description} onChange={(e) => setMilestones(replace(milestones, m.key, { description: e.target.value }))} />
              </Field>
              <Field label="สัดส่วน (%)" error={fields[`milestones.${i}.pct`]}>
                <input inputMode="decimal" value={m.pct} onChange={(e) => setMilestones(replace(milestones, m.key, { pct: decimalOnly(e.target.value) }))} />
              </Field>
              <Field label="กำหนด (ถ้ามี)" error={fields[`milestones.${i}.dueDate`]}>
                <input type="date" value={m.dueDate ?? ''} onChange={(e) => setMilestones(replace(milestones, m.key, { dueDate: e.target.value || null }))} />
              </Field>
              <button type="button" disabled={milestones.length === 1} aria-label={`ลบงวดที่ ${i + 1}`} onClick={() => setMilestones(milestones.filter((x) => x.key !== m.key))}>ลบ</button>
            </div>
          ))}
          <p role="status" className={Number(total) === 100 ? 'muted' : 'field-error'}>รวม {formatQty(total)}% {Number(total) !== 100 && 'ต้องรวมได้ 100% พอดี'}</p>
          <button type="button" onClick={() => setMilestones([...milestones, newMilestone()])}>เพิ่มงวด</button>
        </fieldset>

        <fieldset>
          <legend>หนังสือค้ำประกัน (LG)</legend>
          {guarantees.map((g, i) => (
            <div className="row-fields" key={g.key}>
              <Field label={`ฉบับที่ ${i + 1} ประเภท`} error={fields[`guarantees.${i}.kind`]}>
                <select value={g.kind} onChange={(e) => setGuarantees(replace(guarantees, g.key, { kind: e.target.value as Schemas['GuaranteeKind'] }))}>
                  {Object.entries(GUARANTEE_KINDS).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
                </select>
              </Field>
              <Field label="ธนาคาร" error={fields[`guarantees.${i}.bankName`]}><input value={g.bankName} onChange={(e) => setGuarantees(replace(guarantees, g.key, { bankName: e.target.value }))} /></Field>
              <Field label="เลขที่" error={fields[`guarantees.${i}.referenceNo`]}><input value={g.referenceNo} onChange={(e) => setGuarantees(replace(guarantees, g.key, { referenceNo: e.target.value }))} /></Field>
              <Field label="วงเงิน (บาท)" error={fields[`guarantees.${i}.amount`]}>
                <input inputMode="decimal" value={g.amount} onChange={(e) => setGuarantees(replace(guarantees, g.key, { amount: decimalOnly(e.target.value) }))} />
              </Field>
              <Field label="หมดอายุ" error={fields[`guarantees.${i}.expiresOn`]}>
                <input type="date" value={g.expiresOn} onChange={(e) => setGuarantees(replace(guarantees, g.key, { expiresOn: e.target.value }))} />
              </Field>
              <button type="button" aria-label={`ลบหนังสือค้ำประกันฉบับที่ ${i + 1}`} onClick={() => setGuarantees(guarantees.filter((x) => x.key !== g.key))}>ลบ</button>
            </div>
          ))}
          <button type="button" onClick={() => setGuarantees([...guarantees, newGuarantee()])}>เพิ่มหนังสือค้ำประกัน</button>
        </fieldset>

        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !complete || !head.projectId}>บันทึกฉบับร่าง</button>
          <Link className="button" to={existing ? `/contracts/${existing.id}` : '/contracts'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
