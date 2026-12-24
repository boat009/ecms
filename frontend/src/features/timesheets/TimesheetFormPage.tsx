import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { ProjectField, WbsSelect } from '../../components/ProjectWbs'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { decimalOnly, sum } from '../../lib/decimal'
import { formatQty, todayInBangkok } from '../../lib/format'
import { useLines } from '../../lib/useLines'
import { useSave } from '../../lib/useSave'
import { useTimesheet, WORKER_KINDS } from './timesheetData'

export function TimesheetFormPage() {
  const { id } = useParams()
  const existing = useTimesheet(id)
  if (existing.error) return <ErrorNote error={existing.error} />
  if (id && !existing.data) return <Loading />
  return <TimesheetForm existing={existing.data} />
}

const BLANK = { workerId: '', wbsId: '', hours: '8' }

function TimesheetForm({ existing }: { existing: Schemas['Timesheet'] | undefined }) {
  const navigate = useNavigate()
  const [projectId, setProjectId] = useState(existing?.projectId ?? '')
  const [workDate, setWorkDate] = useState(existing?.workDate ?? todayInBangkok())
  const [note, setNote] = useState(existing?.note ?? '')
  const { lines, add, remove, change, reset } = useLines(BLANK, existing?.lines.map(({ workerId, wbsId, hours }) => ({ workerId, wbsId, hours })))
  const workers = useQuery({ queryKey: ['workers'], queryFn: () => unwrap(api.GET('/api/v1/workers')) })
  const { save, isPending, error, fields } = useSave(
    (body: Schemas['TimesheetInput'], key) =>
      existing
        ? unwrap(api.PUT('/api/v1/timesheets/{id}', { params: { path: { id: existing.id } }, body: { ...body, version: existing.version } }))
        : unwrap(api.POST('/api/v1/timesheets', { params: { header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`/timesheets/${saved.id}`),
  )
  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${existing.docNo}` : 'ลงเวลา'} detail="คนเดียวทำหลาย WBS ในวันเดียวได้ โดยแยกคนละบรรทัด" />
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save({ projectId, workDate, note, lines: lines.map(({ workerId, wbsId, hours }) => ({ workerId, wbsId, hours })) }) }}>
        <ErrorNote error={workers.error ?? error} />
        <div className="grid">
          <ProjectField value={projectId} disabled={!!existing} error={fields.projectId} onChange={(id) => { setProjectId(id); reset() }} />
          <Field label="วันที่ทำงาน" error={fields.workDate}><input type="date" max={todayInBangkok()} value={workDate} onChange={(e) => setWorkDate(e.target.value)} required /></Field>
          <Field label="หมายเหตุ" error={fields.note}><input value={note} onChange={(e) => setNote(e.target.value)} /></Field>
        </div>
        <fieldset className="wide-set">
          <legend>แรงงานและเครื่องจักร</legend>
          {fields.lines && <p className="field-error">{fields.lines}</p>}
          {lines.map((l, i) => (
            <div className="row-fields" key={l.key}>
              <Field label={`ชื่อ บรรทัดที่ ${i + 1}`} error={fields[`lines.${i}.workerId`]}>
                <select value={l.workerId} onChange={(e) => change(l.key, { workerId: e.target.value })} required>
                  <option value="">เลือกคนหรือเครื่องจักร</option>
                  {(['LABOR', 'MACHINE'] as const).map((kind) => (
                    <optgroup key={kind} label={WORKER_KINDS[kind]}>
                      {workers.data?.filter((w) => w.kind === kind).map((w) => <option key={w.id} value={w.id}>{w.employeeId} {w.name}</option>)}
                    </optgroup>
                  ))}
                </select>
              </Field>
              <Field label="WBS" error={fields[`lines.${i}.wbsId`]}><WbsSelect projectId={projectId} value={l.wbsId} onChange={(wbsId) => change(l.key, { wbsId })} /></Field>
              <Field label="ชั่วโมง" error={fields[`lines.${i}.hours`]}><input inputMode="decimal" value={l.hours} onChange={(e) => change(l.key, { hours: decimalOnly(e.target.value) })} required /></Field>
              <button type="button" disabled={lines.length === 1} onClick={() => remove(l.key)} aria-label={`ลบบรรทัดที่ ${i + 1}`}>ลบ</button>
            </div>
          ))}
          <button type="button" className="fit" onClick={add}>เพิ่มบรรทัด</button>
          <p className="strong">รวม {formatQty(sum(lines.map((l) => l.hours), 2))} ชั่วโมง</p>
        </fieldset>
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !projectId || !workDate || !lines.every((l) => l.workerId && l.wbsId && Number(l.hours) > 0)}>บันทึกฉบับร่าง</button>
          <Link className="button" to={existing ? `/timesheets/${existing.id}` : '/timesheets'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
