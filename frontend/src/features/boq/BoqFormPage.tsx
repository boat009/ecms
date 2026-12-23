import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { FileImport, rawFile } from '../../components/FileImport'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { decimalOnly, sum } from '../../lib/decimal'
import { formatBaht } from '../../lib/format'
import { usePaged } from '../../lib/usePaged'
import { useRowErrors } from '../../lib/useRowErrors'
import { useSave } from '../../lib/useSave'
import { useProjects } from '../projects/useProjects'
import { useWbsCodes } from '../wbs/useWbsCodes'
import { useBoq } from './useBoq'

type Line = Schemas['BOQLine'] & { key: string }

const keyed = (line: Schemas['BOQLine']): Line => ({ ...line, key: crypto.randomUUID() })
const newLine = () => keyed({ wbsCode: '', itemCode: '', description: '', unit: '', qty: '', sellingAmount: '', controlAmount: '' })
const isBlank = (l: Line) => !l.wbsCode && !l.itemCode && !l.description && !l.unit && !l.qty && !l.sellingAmount && !l.controlAmount
const isNumber = (value: string) => /^\d+(\.\d+)?$/.test(value)
const isOver = (l: Line) => isNumber(l.controlAmount) && isNumber(l.sellingAmount) && Number(l.controlAmount) > Number(l.sellingAmount)

export function BoqFormPage() {
  const { id } = useParams()
  const existing = useBoq(id)
  if (existing.error) return <ErrorNote error={existing.error} />
  if (id && !existing.data) return <Loading />
  return <BoqForm key={id ?? 'new'} existing={existing.data} />
}

function BoqForm({ existing }: { existing: Schemas['BOQ'] | undefined }) {
  const navigate = useNavigate()
  const projects = useProjects()
  const [projectId, setProjectId] = useState(existing?.projectId ?? '')
  const [overPriceReason, setOverPriceReason] = useState(existing?.overPriceReason ?? '')
  const [lines, setLines] = useState<Line[]>(() => existing?.lines.map(keyed) ?? [newLine()])
  const { save, isPending, error, fields } = useSave(
    (input: Schemas['BOQInput'], key) =>
      existing
        ? unwrap(api.PUT('/api/v1/boqs/{id}', { params: { path: { id: existing.id } }, body: { ...input, version: existing.version } }))
        : unwrap(api.POST('/api/v1/boqs', { params: { header: { 'Idempotency-Key': key } }, body: input })),
    (saved) => void navigate(`/boq/${saved.id}`),
  )
  const onSubmit = () => save({
    projectId, overPriceReason,
    lines: lines.map(({ wbsCode, itemCode, description, unit, qty, sellingAmount, controlAmount }) => ({ wbsCode, itemCode, description, unit, qty, sellingAmount, controlAmount })),
  })
  const over = lines.filter(isOver).length
  const complete = projectId !== '' && lines.every((l) => l.wbsCode && isNumber(l.qty) && isNumber(l.sellingAmount) && isNumber(l.controlAmount))

  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${existing.docNo}` : 'สร้าง BOQ'} detail="นำเข้าจาก Excel แล้วตรวจแก้ในตารางก่อนบันทึก หรือกรอกทีละบรรทัด" />
      <FileImport detail={`ไม่เกิน 5 MB และ 5,000 บรรทัด${lines.every(isBlank) ? '' : ' รายการในตารางด้านล่างจะถูกแทนที่'}`} templateHref="/api/v1/boqs/template"
        parse={async (file) => { const { lines: rows, errors } = await unwrap(api.POST('/api/v1/boqs/parse', rawFile(file))); return { rows, errors } }}
        onImport={(imported) => setLines(imported.map(keyed))} />
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); onSubmit() }}>
        <ErrorNote error={projects.error ?? error} withFields />
        <div className="grid">
          <Field label="โครงการ" error={fields.projectId}>
            <select value={projectId} onChange={(e) => setProjectId(e.target.value)} disabled={!!existing}>
              <option value="">เลือกโครงการ</option>
              {projects.data?.map((p) => <option key={p.id} value={p.id}>{p.code} {p.name}</option>)}
            </select>
          </Field>
          {(over > 0 || overPriceReason) && (
            <Field label="เหตุผลที่งบสูงกว่าราคาเสนอขาย" error={fields.overPriceReason} hint={`${over} บรรทัด ต้องระบุก่อนส่งอนุมัติ`}>
              <input value={overPriceReason} onChange={(e) => setOverPriceReason(e.target.value)} />
            </Field>
          )}
        </div>
        <LineTable lines={lines} setLines={setLines} error={error} />
        <dl>
          <div><dt>ราคาเสนอขายรวม (บาท)</dt><dd className="strong">{formatBaht(sum(lines.map((l) => l.sellingAmount), 2))}</dd></div>
          <div><dt>Control Budget รวม (บาท)</dt><dd className="strong">{formatBaht(sum(lines.map((l) => l.controlAmount), 2))}</dd></div>
        </dl>
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !complete}>{isPending ? 'กำลังบันทึก' : 'บันทึกฉบับร่าง'}</button>
          <Link className="button" to={existing ? `/boq/${existing.id}` : '/boq'}>ยกเลิก</Link>
          {!complete && <span className="muted">เลือกโครงการ และกรอก WBS ปริมาณ และราคาให้ครบทุกบรรทัด</span>}
        </div>
      </form>
    </>
  )
}

function LineTable({ lines, setLines, error }: { lines: Line[]; setLines: (lines: Line[]) => void; error: Error | null }) {
  const wbs = useWbsCodes()
  const items = useQuery({ queryKey: ['items'], queryFn: () => unwrap(api.GET('/api/v1/items')) })
  const { visible, offset, pager, showRow } = usePaged(lines)
  const problems = useRowErrors(error, 'lines', showRow)

  const setLine = (key: string, change: Partial<Line>) => setLines(lines.map((l) => (l.key === key ? { ...l, ...change } : l)))
  const setItem = (line: Line, itemCode: string) => {
    const item = items.data?.find((i) => i.code === itemCode)
    setLine(line.key, item ? { itemCode, unit: item.unit, description: line.description || `${item.name} ${item.spec}`.trim() } : { itemCode })
  }
  return (
    <fieldset className="wide-set">
      <legend>รายการ {lines.length} บรรทัด</legend>
      <ErrorNote error={wbs.error ?? items.error} />
      {pager}
      <datalist id="item-codes">{items.data?.map((i) => <option key={i.id} value={i.code}>{i.name} {i.spec}</option>)}</datalist>
      <div className="table-wrap">
        <table className="edit-table">
          <thead><tr><th>ที่</th><th>WBS</th><th>รหัสสินค้า</th><th>รายละเอียด</th><th>หน่วย</th><th className="num">ปริมาณ</th><th className="num">ราคาเสนอขายรวม</th><th className="num">Control Budget รวม</th><th /></tr></thead>
          <tbody>
            {visible.map((l, i) => {
              const no = offset + i + 1
              const messages = problems.get(no - 1)
              const text = (field: 'description' | 'unit', label: string) => <input aria-label={`${label} บรรทัดที่ ${no}`} value={l[field]} onChange={(e) => setLine(l.key, { [field]: e.target.value })} />
              const number = (field: 'qty' | 'sellingAmount' | 'controlAmount', label: string) => (
                <input inputMode="decimal" aria-label={`${label} บรรทัดที่ ${no}`} value={l[field]} onChange={(e) => setLine(l.key, { [field]: decimalOnly(e.target.value) })} />
              )
              return (
                <tr key={l.key} className={messages ? 'invalid' : ''}>
                  <td>{no}</td>
                  <td>
                    <select aria-label={`WBS บรรทัดที่ ${no}`} value={l.wbsCode} onChange={(e) => setLine(l.key, { wbsCode: e.target.value })}>
                      <option value="">เลือก</option>
                      {wbs.data?.filter((w) => w.isActive || w.code === l.wbsCode).map((w) => <option key={w.id} value={w.code}>{w.code} {w.name}</option>)}
                    </select>
                  </td>
                  <td><input list="item-codes" aria-label={`รหัสสินค้า บรรทัดที่ ${no}`} value={l.itemCode} onChange={(e) => setItem(l, e.target.value)} /></td>
                  <td className="wide">{text('description', 'รายละเอียด')}{messages && <div className="field-error">{messages.join(' · ')}</div>}</td>
                  <td>{text('unit', 'หน่วย')}</td>
                  <td className="num">{number('qty', 'ปริมาณ')}</td>
                  <td className="num">{number('sellingAmount', 'ราคาเสนอขาย')}</td>
                  <td className="num">{number('controlAmount', 'Control Budget')}{isOver(l) && <div className="field-error">สูงกว่าราคาเสนอขาย</div>}</td>
                  <td><button type="button" disabled={lines.length === 1} aria-label={`ลบบรรทัดที่ ${no}`} onClick={() => setLines(lines.filter((x) => x.key !== l.key))}>ลบ</button></td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
      <button type="button" className="fit" onClick={() => { setLines([...lines, newLine()]); showRow(lines.length) }}>เพิ่มบรรทัด</button>
    </fieldset>
  )
}
