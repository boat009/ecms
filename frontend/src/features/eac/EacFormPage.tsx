import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { ProjectField } from '../../components/ProjectWbs'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { monthOf } from '../../lib/dates'
import { decimalOnly, subtract, sum } from '../../lib/decimal'
import { formatBaht, formatMonth, todayInBangkok } from '../../lib/format'
import { useSave } from '../../lib/useSave'
import { useEac } from './useEac'

const MONTHS_BACK = 5

export function EacFormPage() {
  const { id } = useParams()
  const existing = useEac(id)
  if (existing.error) return <ErrorNote error={existing.error} />
  if (id && !existing.data) return <Loading />
  return <EacForm existing={existing.data} />
}

type Typed = Record<string, { toComplete: string; note: string }>

function EacForm({ existing }: { existing: Schemas['EAC'] | undefined }) {
  const navigate = useNavigate()
  const [query] = useSearchParams()
  const today = todayInBangkok()
  const [projectId, setProjectId] = useState(existing?.projectId ?? query.get('project') ?? '')
  const [period, setPeriod] = useState(existing?.period ?? query.get('period') ?? monthOf(today, -1))
  const [note, setNote] = useState(existing?.note ?? '')
  const [typed, setTyped] = useState<Typed>(() => Object.fromEntries(existing?.lines.map((l) => [l.wbsId, { toComplete: l.toComplete, note: l.note }]) ?? []))
  const position = useQuery({
    queryKey: ['cost-position', projectId, period],
    queryFn: () => unwrap(api.GET('/api/v1/projects/{id}/cost-position', { params: { path: { id: projectId }, query: { period } } })),
    enabled: projectId !== '',
  })
  const { save, isPending, error, fields } = useSave(
    (body: Schemas['EACInput'], key) =>
      existing
        ? unwrap(api.PUT('/api/v1/eac-reviews/{id}', { params: { path: { id: existing.id } }, body: { ...body, version: existing.version } }))
        : unwrap(api.POST('/api/v1/eac-reviews', { params: { header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`/eac/${saved.id}`),
  )
  const rows = position.data ?? []
  const of = (id: string) => typed[id] ?? { toComplete: '', note: '' }
  const set = (id: string, change: Partial<Typed[string]>) => setTyped({ ...typed, [id]: { ...of(id), ...change } })
  const total = sum([...rows.map((r) => r.actual), ...rows.map((r) => of(r.wbsId).toComplete)], 2)
  const control = sum(rows.map((r) => r.control), 2)
  /** ถือว่างานที่เหลือใช้เงินเท่ากับงบที่เหลือ เป็นจุดเริ่มต้นให้ปรับทีละ WBS */
  const fillFromBudget = () => setTyped(Object.fromEntries(rows.map((r) => {
    const left = subtract(r.control, r.actual, 2)
    return [r.wbsId, { ...of(r.wbsId), toComplete: of(r.wbsId).toComplete || (left.startsWith('-') ? '0' : left) }]
  })))
  return (
    <>
      <PageHeader title={existing ? `แก้ไข EAC ${existing.docNo}` : 'ทบทวน EAC'} detail="กรอกต้นทุนที่ยังต้องใช้จนงานเสร็จของแต่ละ WBS รวม Committed ที่ยังไม่รับของด้วย" />
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save({ projectId, period, note, lines: rows.map((r) => ({ wbsId: r.wbsId, ...of(r.wbsId) })) }) }}>
        <ErrorNote error={error} />
        {existing?.status === 'APPROVED' && <p className="note warn">EAC นี้อนุมัติแล้ว เมื่อบันทึกจะกลับเป็นฉบับร่างและต้องส่งอนุมัติใหม่</p>}
        <div className="grid">
          <ProjectField value={projectId} disabled={!!existing} error={fields.projectId} onChange={(id) => { setProjectId(id); setTyped({}) }} />
          <Field label="งวด" error={fields.period}>
            <select value={period} disabled={!!existing} onChange={(e) => setPeriod(e.target.value)}>
              {[...new Set([...Array.from({ length: MONTHS_BACK + 1 }, (_, i) => monthOf(today, -i)), period])].map((m) => <option key={m} value={m}>{formatMonth(m)}</option>)}
            </select>
          </Field>
        </div>
        <ErrorNote error={position.error} />
        {position.isFetching && !position.data && <Loading />}
        {position.data?.length === 0 && <p className="note warn">โครงการนี้ยังไม่มี Control Budget จึงทบทวน EAC ไม่ได้</p>}
        {rows.length > 0 && (
          <fieldset className="wide-set">
            <legend>ต้นทุนราย WBS</legend>
            {fields.lines && <p className="field-error">{fields.lines}</p>}
            <button type="button" className="fit" onClick={fillFromBudget}>เติมช่องว่างด้วยงบที่เหลือ</button>
            <div className="table-wrap">
              <table className="edit-table">
                <thead><tr><th>WBS</th><th className="num">งบ (บาท)</th><th className="num">ใช้ไปแล้ว (บาท)</th><th className="num">Committed (บาท)</th><th className="num">ต้องใช้อีก (บาท)</th><th className="num">EAC (บาท)</th><th>คำอธิบาย</th></tr></thead>
                <tbody>
                  {rows.map((r, i) => {
                    const line = of(r.wbsId)
                    const eac = sum([r.actual, line.toComplete], 2)
                    const problem = fields[`lines.${i}.toComplete`] ?? fields[`lines.${i}.note`]
                    return (
                      <tr key={r.wbsId} className={problem ? 'invalid' : ''}>
                        <td>{r.wbsCode} {r.wbsName}{problem && <div className="field-error">{problem}</div>}</td>
                        <td className="num">{formatBaht(r.control)}</td>
                        <td className="num">{formatBaht(r.actual)}</td>
                        <td className="num">{formatBaht(r.committed)}</td>
                        <td className="num"><input inputMode="decimal" aria-label={`ต้องใช้อีก ${r.wbsCode}`} value={line.toComplete} onChange={(e) => set(r.wbsId, { toComplete: decimalOnly(e.target.value) })} /></td>
                        <td className="num">{line.toComplete && <span className={subtract(r.control, eac, 2).startsWith('-') ? 'over' : ''}>{formatBaht(eac)}</span>}</td>
                        <td className="wide"><input aria-label={`คำอธิบาย ${r.wbsCode}`} value={line.note} onChange={(e) => set(r.wbsId, { note: e.target.value })} /></td>
                      </tr>
                    )
                  })}
                </tbody>
                <tfoot><tr><th>รวม</th><td className="num">{formatBaht(control)}</td><td className="num">{formatBaht(sum(rows.map((r) => r.actual), 2))}</td><td className="num">{formatBaht(sum(rows.map((r) => r.committed), 2))}</td><td className="num">{formatBaht(sum(rows.map((r) => of(r.wbsId).toComplete), 2))}</td><td className="num">{formatBaht(total)}</td><td /></tr></tfoot>
              </table>
            </div>
          </fieldset>
        )}
        <Field label="สรุปการทบทวน" error={fields.note}><textarea rows={2} value={note} onChange={(e) => setNote(e.target.value)} /></Field>
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || rows.length === 0 || !rows.every((r) => of(r.wbsId).toComplete)}>บันทึกฉบับร่าง</button>
          <Link className="button" to={existing ? `/eac/${existing.id}` : '/eac'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
