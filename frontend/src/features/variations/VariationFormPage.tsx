import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { useMe } from '../../app/auth'
import { ProjectField, WbsSelect } from '../../components/ProjectWbs'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { decimalOnly, digitsOnly, sum } from '../../lib/decimal'
import { formatBaht } from '../../lib/format'
import { useLines } from '../../lib/useLines'
import { useSave } from '../../lib/useSave'
import { useVariation, VARIATION_KINDS } from './variationData'

export function VariationFormPage() {
  const { id } = useParams()
  const existing = useVariation(id)
  if (existing.error) return <ErrorNote error={existing.error} />
  if (id && !existing.data) return <Loading />
  return <VariationForm existing={existing.data} />
}

type Kind = Schemas['VariationInput']['kind']

const EFFECT: Record<Kind, string> = {
  ADDITION: 'เมื่อลูกค้าอนุมัติ ระบบเพิ่มงบของ WBS และมูลค่าสัญญา',
  OMISSION: 'กรอกยอดเป็นจำนวนบวก เมื่อลูกค้าอนุมัติ ระบบลดงบของ WBS และมูลค่าสัญญา',
  REWORK: 'ใช้กับงานแก้ที่เกิดจากเราเอง ต้นทุนลงเป็นผลขาดทุนเมื่ออนุมัติภายใน กรอกเฉพาะต้นทุนที่ยังไม่ได้บันทึกผ่านเอกสารอื่น',
}

const BLANK = { wbsId: '', description: '', selling: '', control: '' }

/** งานลดเก็บเป็นยอดติดลบ แต่ในฟอร์มกรอกเป็นยอดบวก */
const positive = (value: string | null) => (value ?? '').replace('-', '')

function VariationForm({ existing }: { existing: Schemas['Variation'] | undefined }) {
  const me = useMe()
  const navigate = useNavigate()
  const [projectId, setProjectId] = useState(existing?.projectId ?? '')
  const [kind, setKind] = useState<Kind>(existing?.kind ?? 'ADDITION')
  const [reason, setReason] = useState(existing?.reason ?? '')
  const [days, setDays] = useState(String(Math.abs(existing?.deliveryDays ?? 0)))
  const [earlier, setEarlier] = useState((existing?.deliveryDays ?? 0) < 0)
  const { lines, add, remove, change, reset } = useLines(BLANK, existing?.lines.map((l) => ({ wbsId: l.wbsId, description: l.description, selling: positive(l.selling), control: positive(l.control) })))
  const { save, isPending, error, fields } = useSave(
    (body: Schemas['VariationInput'], key) =>
      existing
        ? unwrap(api.PUT('/api/v1/variation-orders/{id}', { params: { path: { id: existing.id } }, body: { ...body, version: existing.version } }))
        : unwrap(api.POST('/api/v1/variation-orders', { params: { header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`/variation-orders/${saved.id}`),
  )
  const rework = kind === 'REWORK'
  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${existing.docNo}` : 'สร้าง VO'} detail={EFFECT[kind]} />
      <form className="card form" noValidate onSubmit={(e) => {
        e.preventDefault()
        save({
          projectId, kind, reason, deliveryDays: rework ? 0 : Number(days) * (earlier ? -1 : 1),
          lines: lines.map(({ wbsId, description, selling, control }) => ({ wbsId, description, selling: rework ? '0' : selling || '0', control: control || '0' })),
        })
      }}>
        <ErrorNote error={error} />
        {me.hidesCost && <p className="note">Senior QS จะใส่ราคาและส่งอนุมัติให้หลังจากคุณบันทึก</p>}
        <div className="grid">
          <ProjectField value={projectId} disabled={!!existing} error={fields.projectId} onChange={(id) => { setProjectId(id); reset() }} />
          <Field label="ประเภท" error={fields.kind}>
            <select value={kind} disabled={!!existing} onChange={(e) => setKind(e.target.value as Kind)}>
              {(Object.keys(VARIATION_KINDS) as Kind[]).map((k) => <option key={k} value={k}>{VARIATION_KINDS[k]}</option>)}
            </select>
          </Field>
          {!rework && (
            <>
              <Field label="ผลต่อวันส่งมอบ"><select value={earlier ? 'EARLIER' : 'LATER'} onChange={(e) => setEarlier(e.target.value === 'EARLIER')}><option value="LATER">ขยายเวลา</option><option value="EARLIER">ส่งเร็วขึ้น</option></select></Field>
              <Field label="จำนวนวัน (0 คือไม่กระทบ)" error={fields.deliveryDays}><input inputMode="numeric" value={days} onChange={(e) => setDays(digitsOnly(e.target.value))} /></Field>
            </>
          )}
        </div>
        <Field label="เหตุผล" error={fields.reason}><textarea rows={2} value={reason} onChange={(e) => setReason(e.target.value)} required /></Field>
        <fieldset className="wide-set">
          <legend>รายการงาน</legend>
          {fields.lines && <p className="field-error">{fields.lines}</p>}
          {lines.map((l, i) => (
            <div className="row-fields" key={l.key}>
              <Field label={`WBS บรรทัดที่ ${i + 1}`} error={fields[`lines.${i}.wbsId`]}><WbsSelect projectId={projectId} value={l.wbsId} onChange={(wbsId) => change(l.key, { wbsId })} /></Field>
              <Field label="รายละเอียดงาน" error={fields[`lines.${i}.description`]}><input value={l.description} onChange={(e) => change(l.key, { description: e.target.value })} required /></Field>
              {!me.hidesCost && !rework && <Field label="ราคาขาย (บาท)" error={fields[`lines.${i}.selling`]}><input inputMode="decimal" value={l.selling} onChange={(e) => change(l.key, { selling: decimalOnly(e.target.value) })} /></Field>}
              {!me.hidesCost && <Field label="ต้นทุน (บาท)" error={fields[`lines.${i}.control`]}><input inputMode="decimal" value={l.control} onChange={(e) => change(l.key, { control: decimalOnly(e.target.value) })} /></Field>}
              <button type="button" disabled={lines.length === 1} onClick={() => remove(l.key)} aria-label={`ลบบรรทัดที่ ${i + 1}`}>ลบ</button>
            </div>
          ))}
          <button type="button" className="fit" onClick={add}>เพิ่มรายการ</button>
          {!me.hidesCost && <p className="strong">รวม{!rework && `ราคาขาย ${formatBaht(sum(lines.map((l) => l.selling), 2))} บาท `}ต้นทุน {formatBaht(sum(lines.map((l) => l.control), 2))} บาท</p>}
        </fieldset>
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !projectId || !reason.trim() || !lines.every((l) => l.wbsId && l.description.trim())}>บันทึกฉบับร่าง</button>
          <Link className="button" to={existing ? `/variation-orders/${existing.id}` : '/variation-orders'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
