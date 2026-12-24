import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { decimalOnly } from '../../lib/decimal'
import { useSave } from '../../lib/useSave'
import { groupKey, isApprover, useRoles, useToaVersion, type ToaGroup, type ToaRole } from './settingsData'

type Band = ToaGroup['bands'][number]

export function ToaEditPage() {
  const { id = '' } = useParams()
  const version = useToaVersion(id)
  const roles = useRoles()
  const error = version.error ?? roles.error
  if (error) return <ErrorNote error={error} />
  if (!version.data || !roles.data) return <Loading />
  if (!version.data.canEdit) return <p className="note warn">ฉบับนี้แก้ไขไม่ได้แล้ว <Link to={`/settings/toa/${id}`}>เปิดดู</Link></p>
  return <ToaForm version={version.data} roles={roles.data.filter((r) => isApprover(r.tier))} />
}

const same = (a: ToaGroup | undefined, b: ToaGroup) => JSON.stringify(a?.bands) === JSON.stringify(b.bands)

function ToaForm({ version: v, roles }: { version: Schemas['ToaVersionDetail']; roles: Schemas['RoleInfo'][] }) {
  const navigate = useNavigate()
  const [name, setName] = useState(v.name === v.docNo ? '' : v.name)
  const [reason, setReason] = useState(v.reason)
  const [groups, setGroups] = useState(v.groups)
  const [query, setQuery] = useState('')
  const { save, isPending, error, fields } = useSave(
    (body: Schemas['ToaVersionInput']) => unwrap(api.PUT('/api/v1/settings/toa-versions/{id}', { params: { path: { id: v.id } }, body: { ...body, version: v.version } })),
    () => void navigate(`/settings/toa/${v.id}`),
  )
  const base = new Map(v.baseGroups.map((g) => [groupKey(g), g]))
  const edited = groups.filter((g) => !same(base.get(groupKey(g)), g)).length
  const hasError = (i: number) => Object.keys(fields).some((f) => f === `groups.${i}` || f.startsWith(`groups.${i}.`))
  return (
    <form className="stack" noValidate onSubmit={(e) => { e.preventDefault(); save({ name, reason, groups }) }}>
      <PageHeader title={`แก้ไข ${v.docNo}`} detail="แก้วงเงินและผู้อนุมัติ แล้วบันทึกเพื่อเทียบกับฉบับที่ใช้อยู่ก่อนส่งให้ MD" />
      <ErrorNote error={error} />
      {groups.some((_, i) => hasError(i)) && <p className="note bad">โปรดแก้: {groups.filter((_, i) => hasError(i)).map((g) => g.description).join(', ')}</p>}
      <section className="card">
        <div className="grid">
          <Field label="ชื่อฉบับ" error={fields.name}><input value={name} onChange={(e) => setName(e.target.value)} /></Field>
          <Field label="เหตุผลที่แก้" error={fields.reason}><input value={reason} onChange={(e) => setReason(e.target.value)} /></Field>
        </div>
      </section>
      <div className="filters">
        <Field label="ค้นหาชนิดเอกสาร"><input type="search" value={query} onChange={(e) => setQuery(e.target.value)} /></Field>
        <span className="muted count-text">แก้แล้ว {edited} ชนิดเอกสาร</span>
      </div>
      {groups.map((g, i) => {
        const original = base.get(groupKey(g))
        const shown = hasError(i) || g.description.toLowerCase().includes(query.trim().toLowerCase())
        return shown && (
          <GroupEditor key={groupKey(g)} group={g} index={i} fields={fields} invalid={hasError(i)} changed={!same(original, g)} roles={roles}
            onChange={(bands) => setGroups(groups.map((x, n) => (n === i ? { ...x, bands } : x)))}
            onReset={() => original && setGroups(groups.map((x, n) => (n === i ? original : x)))} />
        )
      })}
      <div className="actions sticky-actions">
        <button type="submit" className="primary" disabled={isPending || !name.trim() || !reason.trim()}>บันทึกฉบับร่าง</button>
        <Link className="button" to={`/settings/toa/${v.id}`}>ไม่บันทึก</Link>
      </div>
    </form>
  )
}

function GroupEditor({ group: g, index, fields, invalid, changed, roles, onChange, onReset }: {
  group: ToaGroup
  index: number
  fields: Record<string, string>
  invalid: boolean
  changed: boolean
  roles: Schemas['RoleInfo'][]
  onChange: (bands: Band[]) => void
  onReset: () => void
}) {
  const [opened, setOpen] = useState(false)
  const open = opened || invalid
  const { bands } = g
  const change = (n: number, next: Partial<Band>) => onChange(bands.map((b, k) => (k === n ? { ...b, ...next } : b)))
  // ช่วงสุดท้ายไม่จำกัดวงเงินเสมอ ช่วงใหม่จึงแทรกก่อนช่วงสุดท้าย
  const add = () => {
    const last = bands.at(-1)
    if (last) onChange([...bands.slice(0, -1), { ...last, upTo: '' }, last])
  }
  const remove = (n: number) => onChange(bands.filter((_, k) => k !== n).map((b, k, all) => (k === all.length - 1 ? { ...b, upTo: null } : b)))
  return (
    <section className="card">
      <div className="toa-head">
        <h2>{g.description} {changed && <span className="tag warn">แก้แล้ว</span>}</h2>
        {g.locked
          ? <span className="muted">ต้องเป็น MD เสมอ แก้ไม่ได้</span>
          : <div className="actions">{changed && <button type="button" onClick={onReset}>คืนค่าเดิม</button>}<button type="button" aria-expanded={open} aria-label={`${open ? 'ปิด' : 'แก้ไข'} ${g.description}`} onClick={() => setOpen(!open)}>{open ? 'ปิด' : 'แก้ไข'}</button></div>}
      </div>
      {fields[`groups.${index}`] && <span className="field-error">{fields[`groups.${index}`]}</span>}
      {open && !g.locked && (
        <>
          {bands.map((b, n) => {
            const last = n === bands.length - 1
            return (
              <fieldset key={n} className="toa-band">
                <legend className="sr-only">ช่วงวงเงินที่ {n + 1}</legend>
                <div className="toa-limit">
                  <Field label="รหัส"><input value={b.code} maxLength={20} onChange={(e) => change(n, { code: e.target.value })} /></Field>
                  <Field label="วงเงินไม่เกิน (บาท)">{last ? <input value="ไม่จำกัด" disabled /> : <input inputMode="decimal" value={b.upTo ?? ''} onChange={(e) => change(n, { upTo: decimalOnly(e.target.value) })} />}</Field>
                  {bands.length > 1 && <button type="button" className="danger" aria-label={`ลบช่วงวงเงินที่ ${n + 1}`} onClick={() => remove(n)}>ลบช่วง</button>}
                </div>
                <StepsEditor steps={b.steps} roles={roles} twoSides={g.docType === 'SITE_TO_SITE'} onChange={(steps) => change(n, { steps })} />
                {fields[`groups.${index}.${n}`] && <span className="field-error">{fields[`groups.${index}.${n}`]}</span>}
              </fieldset>
            )
          })}
          <button type="button" className="fit" disabled={bands.length >= 10} onClick={add}>เพิ่มช่วงวงเงิน</button>
        </>
      )}
    </section>
  )
}

const DESTINATION = 'PM@DESTINATION'

function StepsEditor({ steps, roles, twoSides, onChange }: { steps: ToaRole[][]; roles: Schemas['RoleInfo'][]; twoSides: boolean; onChange: (steps: ToaRole[][]) => void }) {
  const set = (n: number, step: ToaRole[]) => onChange(steps.map((s, k) => (k === n ? step : s)).filter((s) => s.length > 0))
  const pick = (value: string): ToaRole => (value === DESTINATION ? { role: 'PM', destination: true } : { role: value, destination: false })
  const options = (
    <>
      {roles.map((r) => <option key={r.code} value={r.code}>{r.name}{twoSides && r.code === 'PM' && ' ต้นทาง'}</option>)}
      {twoSides && <option value={DESTINATION}>ผู้จัดการโครงการ (PM) ปลายทาง</option>}
    </>
  )
  return (
    <ol className="step-edit">
      {steps.map((step, n) => (
        <li key={n}>
          <span className="muted">ขั้นที่ {n + 1}{step.length > 1 && ' อนุมัติพร้อมกัน'}</span>
          {step.map((s, i) => (
            <div key={i} className="step-role">
              <select aria-label={`ผู้อนุมัติขั้นที่ ${n + 1} คนที่ ${i + 1}`} value={s.destination ? DESTINATION : s.role} onChange={(e) => set(n, step.map((x, k) => (k === i ? pick(e.target.value) : x)))}>{options}</select>
              <button type="button" aria-label={`นำผู้อนุมัติขั้นที่ ${n + 1} คนที่ ${i + 1} ออก`} disabled={steps.length === 1 && step.length === 1} onClick={() => set(n, step.filter((_, k) => k !== i))}>ออก</button>
            </div>
          ))}
          <select aria-label={`เพิ่มผู้อนุมัติพร้อมกันในขั้นที่ ${n + 1}`} value="" onChange={(e) => set(n, [...step, pick(e.target.value)])}><option value="">เพิ่มผู้อนุมัติในขั้นนี้</option>{options}</select>
        </li>
      ))}
      {steps.length < 6 && (
        <li>
          <span className="muted">ขั้นที่ {steps.length + 1}</span>
          <select aria-label={`เพิ่มขั้นที่ ${steps.length + 1}`} value="" onChange={(e) => onChange([...steps, [pick(e.target.value)]])}><option value="">เพิ่มขั้นถัดไป</option>{options}</select>
        </li>
      )}
    </ol>
  )
}
