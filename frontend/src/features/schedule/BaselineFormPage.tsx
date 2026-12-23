import { useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { useMe } from '../../app/auth'
import { FileImport, rawFile } from '../../components/FileImport'
import { Empty, ErrorNote, Field, Loading, PageHeader, Status } from '../../components/ui'
import { decimalOnly, sum } from '../../lib/decimal'
import { formatDate, formatQty } from '../../lib/format'
import { usePaged } from '../../lib/usePaged'
import { useRowErrors } from '../../lib/useRowErrors'
import { useSave } from '../../lib/useSave'
import { useWbsCodes } from '../wbs/useWbsCodes'
import { renumber, scaleWeights } from './planEdit'
import { useBaseline, useBaselines, useTimeline } from './useSchedule'

type Task = Schemas['PlanTask'] & { key: string }

const keyed = ({ id, wbsCode, name, weightPct, plannedStart, plannedFinish, predecessors }: Schemas['PlanTask']): Task =>
  ({ id, wbsCode, name, weightPct, plannedStart, plannedFinish, predecessors, key: crypto.randomUUID() })
const newTask = () => keyed({ id: null, wbsCode: '', name: '', weightPct: '', plannedStart: '', plannedFinish: '', predecessors: '' })

/** ใช้ 3 ทาง: แก้ฉบับร่าง (/:id/edit) เริ่มจากแผนที่ใช้งานอยู่ของโครงการ (?projectId=) หรือเริ่มจากฉบับที่ไม่อนุมัติ (?from=) */
export function BaselineFormPage() {
  const me = useMe()
  const { id } = useParams()
  const [params, setParams] = useSearchParams()
  const from = params.get('from')
  const timeline = useTimeline()
  const baselines = useBaselines()
  const managed = timeline.data?.filter((p) => p.pmId === me.id) ?? []
  const wanted = params.get('projectId') ?? (managed.length === 1 ? managed[0]?.id : undefined)
  const project = managed.find((p) => p.id === wanted)
  const baseId = id ?? from ?? project?.baselineId
  const base = useBaseline(baseId)

  const error = timeline.error ?? baselines.error ?? base.error
  if (error) return <ErrorNote error={error} />
  if (!timeline.data || !baselines.data || (baseId && !base.data)) return <Loading />
  if (managed.length === 0) return <Empty>เฉพาะ PM ของโครงการจัดทำแผนได้</Empty>
  const open = baselines.data.find((b) => b.projectId === (project?.id ?? base.data?.projectId) && ['DRAFT', 'RETURNED', 'PENDING_APPROVAL'].includes(b.status))
  if (from && open) return <OpenPlan plan={open} />
  if (base.data && (id || from)) return <PlanForm key={baseId} base={base.data} projectId={base.data.projectId} title={base.data.projectCode} existing={id ? base.data : undefined} />
  return (
    <>
      <PageHeader title="สร้างหรือขอปรับแผน" detail="ถ้าโครงการมีแผนแล้ว ระบบเติมแผนปัจจุบันให้แก้ต่อ" />
      <section className="card">
        <Field label="โครงการ">
          <select value={project?.id ?? ''} onChange={(e) => setParams({ projectId: e.target.value }, { replace: true })}>
            <option value="">เลือกโครงการ</option>
            {managed.map((p) => <option key={p.id} value={p.id}>{p.code} {p.name}</option>)}
          </select>
        </Field>
      </section>
      {open && <OpenPlan plan={open} />}
      {project && !open && <PlanForm key={project.id} base={base.data} projectId={project.id} />}
    </>
  )
}

const OpenPlan = ({ plan }: { plan: Schemas['BaselineSummary'] }) => (
  <p className="note warn">โครงการนี้มีแผนที่ยังไม่จบอยู่แล้ว จัดทำพร้อมกันได้ฉบับเดียว <Link to={`/timeline/baselines/${plan.id}`}>เปิด {plan.docNo}</Link> <Status value={plan.status} /></p>
)

interface Props {
  /** แผนที่ใช้เป็นจุดเริ่มต้น */
  base: Schemas['Baseline'] | undefined
  projectId: string
  existing?: Schemas['Baseline'] | undefined
  title?: string
}

function PlanForm({ base, projectId, existing, title }: Props) {
  const navigate = useNavigate()
  const [reason, setReason] = useState(existing?.reason ?? '')
  const [tasks, setTasks] = useState<Task[]>(() => base?.tasks.map(keyed) ?? [newTask()])
  const { save, isPending, error, fields } = useSave(
    (input: Schemas['BaselineInput'], key) =>
      existing
        ? unwrap(api.PUT('/api/v1/schedule-baselines/{id}', { params: { path: { id: existing.id } }, body: { ...input, version: existing.version } }))
        : unwrap(api.POST('/api/v1/schedule-baselines', { params: { header: { 'Idempotency-Key': key } }, body: input })),
    (saved) => void navigate(`/timeline/baselines/${saved.id}`),
  )
  const onSubmit = () => save({
    projectId, reason,
    tasks: tasks.map(({ id, wbsCode, name, weightPct, plannedStart, plannedFinish, predecessors }) => ({ id, wbsCode, name, weightPct, plannedStart, plannedFinish, predecessors })),
  })
  const total = sum(tasks.map((t) => t.weightPct), 4)
  const finish = tasks.map((t) => t.plannedFinish).filter(Boolean).sort().at(-1)
  const delivery = base?.deliveryDate
  const complete = reason.trim() !== '' && tasks.every((t) => t.wbsCode && t.name.trim() && /^\d+(\.\d+)?$/.test(t.weightPct) && t.plannedStart && t.plannedFinish)

  return (
    <>
      {title && <PageHeader title={existing ? `แก้ไข ${existing.docNo}` : `สร้างแผนใหม่ของ ${title}`} detail={existing?.projectName} />}
      <FileImport detail="ไม่เกิน 5 MB และ 2,000 งาน ไฟล์แม่แบบมีแผนปัจจุบันให้แล้ว งานในตารางด้านล่างจะถูกแทนที่"
        templateHref={`/api/v1/schedule-baselines/template?projectId=${projectId}`}
        parse={async (file) => {
          const { tasks: rows, errors } = await unwrap(api.POST('/api/v1/schedule-baselines/parse', { params: { query: { projectId } }, ...rawFile(file) }))
          return { rows, errors }
        }}
        onImport={(imported) => setTasks(imported.map(keyed))} />
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); onSubmit() }}>
        <ErrorNote error={error} withFields />
        <Field label="เหตุผลของแผนฉบับนี้" error={fields.reason} hint="ผู้อนุมัติเห็นข้อความนี้">
          <input value={reason} onChange={(e) => setReason(e.target.value)} />
        </Field>
        <TaskTable tasks={tasks} setTasks={setTasks} error={error} />
        <dl>
          <div>
            <dt>น้ำหนักรวม</dt>
            <dd className={Number(total) === 100 ? 'strong' : 'strong over'}>{formatQty(total)}%</dd>
          </div>
          <div><dt>วันจบแผน</dt><dd className="strong">{finish ? formatDate(finish) : '-'}</dd></div>
          {delivery && <div><dt>วันส่งมอบ</dt><dd className={finish && finish > delivery ? 'strong over' : 'strong'}>{formatDate(delivery)}</dd></div>}
        </dl>
        {finish && delivery && finish > delivery && <p className="note warn">วันจบแผนเลยวันส่งมอบ เมื่อส่งอนุมัติต้องผ่าน Senior PM และ MD (TOA #15B)</p>}
        {Number(total) !== 100 && Number(total) > 0 && (
          <div className="actions">
            <button type="button" onClick={() => { const scaled = scaleWeights(tasks.map((t) => t.weightPct)); setTasks(tasks.map((t, i) => ({ ...t, weightPct: scaled[i] ?? '' }))) }}>ปรับน้ำหนักให้รวม 100%</button>
            <span className="muted">คงสัดส่วนเดิมของทุกงาน บันทึกร่างได้ก่อน แต่ต้องรวม 100% ก่อนส่งอนุมัติ</span>
          </div>
        )}
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !complete}>{isPending ? 'กำลังบันทึก' : 'บันทึกฉบับร่าง'}</button>
          <Link className="button" to={existing ? `/timeline/baselines/${existing.id}` : '/timeline'}>ยกเลิก</Link>
          {!complete && <span className="muted">กรอกเหตุผล และ WBS ชื่องาน วันที่ น้ำหนักให้ครบทุกงาน</span>}
        </div>
      </form>
    </>
  )
}

function TaskTable({ tasks, setTasks, error }: { tasks: Task[]; setTasks: (tasks: Task[]) => void; error: Error | null }) {
  const wbs = useWbsCodes()
  const { visible, offset, pager, showRow } = usePaged(tasks)
  const problems = useRowErrors(error, 'tasks', showRow)
  const setTask = (key: string, change: Partial<Task>) => setTasks(tasks.map((t) => (t.key === key ? { ...t, ...change } : t)))
  const relink = (list: Task[], next: (no: number) => number | null) => list.map((t) => ({ ...t, predecessors: renumber(t.predecessors, next) }))
  const insertAfter = (no: number) => {
    const linked = relink(tasks, (n) => (n > no ? n + 1 : n))
    setTasks([...linked.slice(0, no), newTask(), ...linked.slice(no)])
    showRow(no)
  }
  const remove = (no: number) => setTasks(relink(tasks.filter((_, i) => i !== no - 1), (n) => (n === no ? null : n > no ? n - 1 : n)))
  return (
    <fieldset className="wide-set">
      <legend>งาน {tasks.length} รายการ</legend>
      <p className="muted">งานก่อนหน้าใส่เลขลำดับ เช่น 3 คือเริ่มหลังงานที่ 3 เสร็จ และ 5SS+2 คือเริ่มหลังงานที่ 5 เริ่มไปแล้ว 2 วัน คั่นหลายงานด้วยจุลภาค</p>
      <ErrorNote error={wbs.error} />
      {pager}
      <div className="table-wrap">
        <table className="edit-table">
          <thead><tr><th>ที่</th><th>WBS</th><th>ชื่องาน</th><th>เริ่ม</th><th>เสร็จ</th><th className="num">น้ำหนัก %</th><th>งานก่อนหน้า</th><th /></tr></thead>
          <tbody>
            {visible.map((t, i) => {
              const no = offset + i + 1
              const messages = problems.get(no - 1)
              const date = (field: 'plannedStart' | 'plannedFinish', label: string) => (
                <input type="date" aria-label={`${label} งานที่ ${no}`} value={t[field]} onChange={(e) => setTask(t.key, { [field]: e.target.value })} />
              )
              return (
                <tr key={t.key} className={messages ? 'invalid' : ''}>
                  <td>{no}</td>
                  <td>
                    <select aria-label={`WBS งานที่ ${no}`} value={t.wbsCode} onChange={(e) => setTask(t.key, { wbsCode: e.target.value })}>
                      <option value="">เลือก</option>
                      {wbs.data?.filter((w) => w.isActive || w.code === t.wbsCode).map((w) => <option key={w.id} value={w.code}>{w.code} {w.name}</option>)}
                    </select>
                  </td>
                  <td className="wide">
                    <input aria-label={`ชื่องานที่ ${no}`} value={t.name} onChange={(e) => setTask(t.key, { name: e.target.value })} />
                    {messages && <div className="field-error">{messages.join(' · ')}</div>}
                  </td>
                  <td>{date('plannedStart', 'วันเริ่ม')}</td>
                  <td>{date('plannedFinish', 'วันเสร็จ')}</td>
                  <td className="num"><input inputMode="decimal" aria-label={`น้ำหนักงานที่ ${no}`} value={t.weightPct} onChange={(e) => setTask(t.key, { weightPct: decimalOnly(e.target.value) })} /></td>
                  <td><input aria-label={`งานก่อนหน้าของงานที่ ${no}`} value={t.predecessors} onChange={(e) => setTask(t.key, { predecessors: e.target.value })} /></td>
                  <td>
                    <div className="row-actions">
                      <button type="button" aria-label={`แทรกงานใต้งานที่ ${no}`} onClick={() => insertAfter(no)}>แทรก</button>
                      <button type="button" disabled={tasks.length === 1} aria-label={`ลบงานที่ ${no}`} onClick={() => remove(no)}>ลบ</button>
                    </div>
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
      <button type="button" className="fit" onClick={() => insertAfter(tasks.length)}>เพิ่มงาน</button>
    </fieldset>
  )
}
