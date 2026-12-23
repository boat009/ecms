import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { ProjectField, WbsSelect } from '../../components/ProjectWbs'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { decimalOnly, sum } from '../../lib/decimal'
import { formatBaht } from '../../lib/format'
import { useLines } from '../../lib/useLines'
import { useSave } from '../../lib/useSave'
import { contractNo, useSubcontract } from './subcontractData'

/** ใช้ทั้งสร้าง แก้ฉบับร่าง และแก้สัญญาที่อนุมัติแล้ว (amend) */
export function SubcontractFormPage({ amend = false }: { amend?: boolean }) {
  const { id } = useParams()
  const existing = useSubcontract(id)
  if (existing.error) return <ErrorNote error={existing.error} />
  if (id && !existing.data) return <Loading />
  return <SubcontractForm existing={existing.data} amend={amend} />
}

const RATES = { advancePct: 'หักคืนเงินล่วงหน้า (%)', retentionPct: 'หักเงินประกันผลงาน (%)', vatPct: 'VAT (%)', whtPct: 'หัก ณ ที่จ่าย (%)' } as const
type Rate = keyof typeof RATES

const BLANK = { id: null as string | null, wbsId: '', description: '', amount: '', certified: '0' }

function SubcontractForm({ existing, amend }: { existing: Schemas['Subcontract'] | undefined; amend: boolean }) {
  const navigate = useNavigate()
  const [projectId, setProjectId] = useState(existing?.projectId ?? '')
  const [vendorId, setVendorId] = useState(existing?.vendorId ?? '')
  const [scope, setScope] = useState(existing?.scope ?? '')
  const [rates, setRates] = useState<Record<Rate, string>>({
    advancePct: existing?.advancePct ?? '0', retentionPct: existing?.retentionPct ?? '5', vatPct: existing?.vatPct ?? '7', whtPct: existing?.whtPct ?? '3',
  })
  const [warrantyUntil, setWarrantyUntil] = useState(existing?.warrantyUntil ?? '')
  const [reason, setReason] = useState('')
  const { lines, add, remove, change, reset } = useLines(BLANK, existing?.lines.map(({ id, wbsId, description, amount, certified }) => ({ id, wbsId, description, amount, certified })))
  const contractors = useQuery({ queryKey: ['contractors'], queryFn: () => unwrap(api.GET('/api/v1/subcontracts/contractors')) })
  const { save, isPending, error, fields } = useSave(
    (body: Schemas['SubcontractInput'], key) => {
      if (!existing) return unwrap(api.POST('/api/v1/subcontracts', { params: { header: { 'Idempotency-Key': key } }, body }))
      const request = { params: { path: { id: existing.id } }, body: { ...body, version: existing.version } }
      return amend ? unwrap(api.POST('/api/v1/subcontracts/{id}/amend', request)) : unwrap(api.PUT('/api/v1/subcontracts/{id}', request))
    },
    (saved) => void navigate(`/subcontracts/${saved.id}`),
  )
  const revised = amend || (existing?.revision ?? 0) > 0
  const ready = projectId && vendorId && scope.trim() && lines.every((l) => l.wbsId && l.description.trim() && Number(l.amount) > 0) && (!amend || reason.trim())
  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${contractNo(existing)}` : 'ทำสัญญาผู้รับเหมาช่วง'}
        detail={amend ? 'บันทึกแล้วระบบส่งอนุมัติใหม่ทั้งหมด ระหว่างรออนุมัติจะเบิกงวดตามสัญญานี้ไม่ได้' : 'เมื่ออนุมัติแล้วมูลค่าสัญญาจะผูกพันงบของแต่ละ WBS'} />
      <form className="card form" noValidate onSubmit={(e) => {
        e.preventDefault()
        save({
          projectId, vendorId, scope, ...rates, warrantyUntil: warrantyUntil || null,
          lines: lines.map(({ id, wbsId, description, amount }) => ({ id, wbsId, description, amount })), ...(amend && { reason }),
        })
      }}>
        <ErrorNote error={contractors.error ?? error} />
        {amend && <Field label="เหตุผลที่แก้ไข" error={fields.reason}><input value={reason} onChange={(e) => setReason(e.target.value)} required /></Field>}
        <div className="grid">
          <ProjectField value={projectId} disabled={revised} error={fields.projectId} onChange={(id) => { setProjectId(id); reset() }} />
          <Field label="ผู้รับเหมา" error={fields.vendorId}>
            <select value={vendorId} disabled={revised} onChange={(e) => setVendorId(e.target.value)} required>
              <option value="">เลือกผู้รับเหมา</option>
              {contractors.data?.map((v) => <option key={v.id} value={v.id}>{v.code} {v.name}</option>)}
            </select>
          </Field>
          <Field label="สิ้นสุดระยะรับประกัน (ถ้ามี)" error={fields.warrantyUntil} hint="คืนเงินประกันได้ตั้งแต่วันนี้เป็นต้นไป"><input type="date" value={warrantyUntil} onChange={(e) => setWarrantyUntil(e.target.value)} /></Field>
        </div>
        <Field label="ขอบเขตงาน" error={fields.scope}><textarea rows={2} value={scope} onChange={(e) => setScope(e.target.value)} required /></Field>
        <div className="grid">
          {(Object.keys(RATES) as Rate[]).map((r) => (
            <Field key={r} label={RATES[r]} error={fields[r]}><input inputMode="decimal" value={rates[r]} onChange={(e) => setRates({ ...rates, [r]: decimalOnly(e.target.value) })} required /></Field>
          ))}
        </div>
        <fieldset className="wide-set">
          <legend>รายการงาน</legend>
          {fields.lines && <p className="field-error">{fields.lines}</p>}
          {lines.map((l, i) => (
            <div className="row-fields" key={l.key}>
              <Field label={`WBS บรรทัดที่ ${i + 1}`} error={fields[`lines.${i}.wbsId`]}><WbsSelect projectId={projectId} value={l.wbsId} onChange={(wbsId) => change(l.key, { wbsId })} /></Field>
              <Field label="รายละเอียดงาน" error={fields[`lines.${i}.description`]}><input value={l.description} onChange={(e) => change(l.key, { description: e.target.value })} required /></Field>
              <Field label="มูลค่า ไม่รวม VAT (บาท)" error={fields[`lines.${i}.amount`]}><input inputMode="decimal" value={l.amount} onChange={(e) => change(l.key, { amount: decimalOnly(e.target.value) })} required /></Field>
              <button type="button" disabled={lines.length === 1 || Number(l.certified) > 0} onClick={() => remove(l.key)} aria-label={`ลบบรรทัดที่ ${i + 1}`}>ลบ</button>
            </div>
          ))}
          <button type="button" className="fit" onClick={add}>เพิ่มรายการ</button>
          <p className="strong">รวม {formatBaht(sum(lines.map((l) => l.amount), 2))} บาท ไม่รวม VAT</p>
        </fieldset>
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !ready}>{amend ? 'บันทึกและส่งอนุมัติใหม่' : 'บันทึกฉบับร่าง'}</button>
          <Link className="button" to={existing ? `/subcontracts/${existing.id}` : '/subcontracts'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
