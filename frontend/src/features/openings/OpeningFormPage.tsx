import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { FileImport, rawFile } from '../../components/FileImport'
import { ProjectField } from '../../components/ProjectWbs'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { dayNumber, dayToDate, monthOf } from '../../lib/dates'
import { decimalOnly, subtract, sum } from '../../lib/decimal'
import { formatBaht, todayInBangkok } from '../../lib/format'
import { usePaged } from '../../lib/usePaged'
import { useRowErrors } from '../../lib/useRowErrors'
import { useSave } from '../../lib/useSave'
import { useWarehouses, warehouseLabel } from '../../lib/useItems'
import { SCOPES, useOpening } from './openingData'

type Input = Schemas['OpeningBalanceInput']
type Line = Schemas['OpeningLine'] & { key: string }

const keyed = (line: Schemas['OpeningLine']): Line => ({ ...line, key: crypto.randomUUID() })
const blank = () => keyed({ wbsCode: '', wbsName: '', itemCode: '', itemName: '', unit: '', cost: '', committed: '', qty: '', value: '' })

export function OpeningFormPage() {
  const { id } = useParams()
  const existing = useOpening(id)
  if (existing.error) return <ErrorNote error={existing.error} />
  if (id && !existing.data) return <Loading />
  return <OpeningForm existing={existing.data} />
}

function OpeningForm({ existing: e }: { existing: Schemas['OpeningBalance'] | undefined }) {
  const navigate = useNavigate()
  const today = todayInBangkok()
  const warehouses = useWarehouses()
  const [form, setForm] = useState<Omit<Input, 'lines'>>(() => ({
    scope: e?.scope ?? 'PROJECT', projectId: e?.projectId ?? null, warehouseId: e?.warehouseId ?? null, asOf: e?.asOf ?? dayToDate(dayNumber(monthOf(today)) - 1), trialBalance: e?.trialBalance ?? '',
    cumulativeBilling: e?.cumulativeBilling ?? '', retentionHeld: e?.retentionHeld ?? '', advanceBalance: e?.advanceBalance ?? '', previousPocPct: e?.previousPocPct ?? '',
  }))
  const set = (change: Partial<Input>) => setForm({ ...form, ...change })
  const [lines, setLines] = useState<Line[]>(() => e?.lines.map(keyed) ?? [blank()])
  const project = form.scope === 'PROJECT'
  const { save, isPending, error, fields } = useSave(
    (body: Input, key) =>
      e
        ? unwrap(api.PUT('/api/v1/opening-balances/{id}', { params: { path: { id: e.id } }, body: { ...body, version: e.version } }))
        : unwrap(api.POST('/api/v1/opening-balances', { params: { header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`/opening-balances/${saved.id}`),
  )
  const target = project ? form.projectId : form.warehouseId
  const warehouse = warehouses.data?.find((w) => w.id === form.warehouseId)
  const query = { scope: form.scope, ...(project ? { projectId: target ?? '' } : { warehouseId: target ?? '' }) }
  const total = sum(lines.map((l) => (project ? l.cost : l.value)), 2)
  const difference = subtract(total, form.trialBalance || '0', 2)
  const restart = (change: Partial<Input>) => { set(change); setLines([blank()]) }
  const money = (field: 'trialBalance' | 'cumulativeBilling' | 'retentionHeld' | 'advanceBalance' | 'previousPocPct', label: string) => (
    <Field label={label} error={fields[field]}><input inputMode="decimal" value={form[field]} onChange={(ev) => set({ [field]: decimalOnly(ev.target.value) })} /></Field>
  )
  return (
    <>
      <PageHeader title={e ? `แก้ไข ${e.docNo}` : 'นำเข้ายอดยกมา'} detail="ยอดรวมต้องตรงกับงบทดลองก่อนส่งรับรอง" />
      <form className="stack" noValidate onSubmit={(ev) => {
        ev.preventDefault()
        const zero = (v: string) => v || '0'
        save({
          ...form, trialBalance: zero(form.trialBalance), cumulativeBilling: zero(form.cumulativeBilling), retentionHeld: zero(form.retentionHeld), advanceBalance: zero(form.advanceBalance), previousPocPct: zero(form.previousPocPct),
          lines: lines.map(({ wbsCode, wbsName, itemCode, itemName, unit, cost, committed, qty, value }) => ({ wbsCode, wbsName, itemCode, itemName, unit, cost: zero(cost), committed: zero(committed), qty: zero(qty), value: zero(value) })),
        })
      }}>
        <section className="card form">
          <ErrorNote error={error ?? warehouses.error} />
          <div className="grid">
            <Field label="ประเภท">
              <select value={form.scope} disabled={!!e} onChange={(ev) => restart({ scope: ev.target.value as Input['scope'], projectId: null, warehouseId: null })}>
                {(Object.keys(SCOPES) as Input['scope'][]).map((s) => <option key={s} value={s}>{SCOPES[s]}</option>)}
              </select>
            </Field>
            {project
              ? <ProjectField value={form.projectId ?? ''} disabled={!!e} error={fields.projectId} onChange={(id) => restart({ projectId: id || null })} />
              : (
                <Field label="คลัง" error={fields.warehouseId}>
                  <select value={form.warehouseId ?? ''} disabled={!!e} onChange={(ev) => restart({ warehouseId: ev.target.value || null })} required>
                    <option value="">เลือกคลัง</option>
                    {warehouses.data?.filter((w) => w.kind !== 'IN_TRANSIT').map((w) => <option key={w.id} value={w.id}>{warehouseLabel(w)}</option>)}
                  </select>
                </Field>
              )}
            <Field label="ยอด ณ วันที่" error={fields.asOf}><input type="date" max={today} value={form.asOf} onChange={(ev) => set({ asOf: ev.target.value })} required /></Field>
            {money('trialBalance', project ? 'ต้นทุนสะสมตามงบทดลอง (บาท)' : 'มูลค่าสินค้าตามงบทดลอง (บาท)')}
          </div>
          {project && <div className="grid">{money('cumulativeBilling', 'วางบิลงานสะสม (บาท)')}{money('retentionHeld', 'เงินประกันที่ลูกค้าหักไว้ (บาท)')}{money('advanceBalance', 'เงินล่วงหน้าที่ยังหักไม่หมด (บาท)')}{money('previousPocPct', 'POC ที่รับรู้แล้ว (%)')}</div>}
        </section>
        {target && (
          <FileImport detail="แม่แบบมีรหัสของโครงการหรือคลังนี้ให้แล้ว การนำเข้าจะแทนที่รายการในตารางด้านล่าง" templateHref={`/api/v1/opening-balances/template?${new URLSearchParams(query)}`}
            parse={async (file) => { const { lines: rows, errors } = await unwrap(api.POST('/api/v1/opening-balances/parse', { params: { query }, ...rawFile(file) })); return { rows, errors } }}
            onImport={(rows) => setLines(rows.map(keyed))} />
        )}
        {target && <Lines lines={lines} setLines={setLines} project={project} withWbs={project || warehouse?.kind === 'SITE'} error={error} message={fields.lines} />}
        <section className="card">
          <p className={Number(difference) === 0 ? 'strong' : 'strong over'}>ยอดนำเข้า {formatBaht(total)} บาท {Number(difference) === 0 ? 'ตรงกับงบทดลอง' : `ต่างจากงบทดลอง ${formatBaht(difference)} บาท`}</p>
          <div className="actions">
            <button type="submit" className="primary" disabled={isPending || !target || !lines.every((l) => (project || l.itemCode) && (l.wbsCode || !(project || warehouse?.kind === 'SITE')))}>บันทึกฉบับร่าง</button>
            <Link className="button" to={e ? `/opening-balances/${e.id}` : '/opening-balances'}>ยกเลิก</Link>
          </div>
        </section>
      </form>
    </>
  )
}

function Lines({ lines, setLines, project, withWbs, error, message }: { lines: Line[]; setLines: (lines: Line[]) => void; project: boolean; withWbs: boolean; error: Error | null; message: string | undefined }) {
  const { visible, offset, pager, showRow } = usePaged(lines)
  const problems = useRowErrors(error, 'lines', showRow)
  const columns: [field: 'wbsCode' | 'itemCode' | 'cost' | 'committed' | 'qty' | 'value', label: string][] = [
    ...(withWbs ? [['wbsCode', 'รหัส WBS'] as ['wbsCode', string]] : []),
    ...(project ? ([['cost', 'ต้นทุนสะสม (บาท)'], ['committed', 'Committed ยกมา (บาท)']] as ['cost' | 'committed', string][]) : ([['itemCode', 'รหัสสินค้า'], ['qty', 'จำนวน'], ['value', 'มูลค่า (บาท)']] as ['itemCode' | 'qty' | 'value', string][])),
  ]
  const isCode = (field: string) => field === 'wbsCode' || field === 'itemCode'
  return (
    <section className="card">
      <h2>รายการ {lines.length} บรรทัด</h2>
      {message && <p className="field-error">{message}</p>}
      {pager}
      <div className="table-wrap">
        <table className="edit-table">
          <thead><tr><th>ที่</th>{columns.map(([f, label]) => <th key={f} className={isCode(f) ? '' : 'num'}>{label}</th>)}<th /></tr></thead>
          <tbody>
            {visible.map((l, i) => {
              const no = offset + i + 1
              const messages = problems.get(no - 1)
              return (
                <tr key={l.key} className={messages ? 'invalid' : ''}>
                  <td>{no}</td>
                  {columns.map(([f, label], n) => (
                    <td key={f} className={isCode(f) ? '' : 'num'}>
                      <input aria-label={`${label} บรรทัดที่ ${no}`} value={l[f]} {...(!isCode(f) && { inputMode: 'decimal' as const })}
                        onChange={(e) => setLines(lines.map((x) => (x.key === l.key ? { ...x, [f]: isCode(f) ? e.target.value : decimalOnly(e.target.value), ...(f === 'wbsCode' && { wbsName: '' }), ...(f === 'itemCode' && { itemName: '' }) } : x)))} />
                      {f === 'wbsCode' && l.wbsName && <div className="muted">{l.wbsName}</div>}
                      {f === 'itemCode' && l.itemName && <div className="muted">{l.itemName}</div>}
                      {n === 0 && messages && <div className="field-error">{messages.join(' · ')}</div>}
                    </td>
                  ))}
                  <td><button type="button" disabled={lines.length === 1} aria-label={`ลบบรรทัดที่ ${no}`} onClick={() => setLines(lines.filter((x) => x.key !== l.key))}>ลบ</button></td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
      <button type="button" className="fit" onClick={() => { setLines([...lines, blank()]); showRow(lines.length) }}>เพิ่มบรรทัด</button>
    </section>
  )
}
