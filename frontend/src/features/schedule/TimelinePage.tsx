import { useDeferredValue, useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import type { Schemas } from '../../api/client'
import { useMe } from '../../app/auth'
import { Empty, ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { formatDate, formatQty } from '../../lib/format'
import { usePaged } from '../../lib/usePaged'
import { Gantt, type Zoom } from './Gantt'
import { useTimeline } from './useSchedule'

type Project = Schemas['TimelineProject']

/** แผนที่ผ่านตัวกรอง taskMatch คือค้นเจอที่ชื่องาน ไม่ใช่ชื่อโครงการ จึงแสดงเฉพาะงานที่ตรง */
type Filtered = Project & { taskMatch: boolean }

function filterProjects(projects: Project[], query: string, pm: string, lateOnly: boolean): Filtered[] {
  const words = query.toLowerCase().split(/\s+/).filter(Boolean)
  const matches = (text: string) => words.every((w) => text.toLowerCase().includes(w))
  return projects.flatMap((p) => {
    if (pm && p.pmId !== pm) return []
    const taskMatch = words.length > 0 && !matches(`${p.code} ${p.name}`)
    const narrowed = taskMatch || lateOnly
    const tasks = narrowed ? p.tasks.filter((t) => (!lateOnly || t.isLate) && (!taskMatch || matches(`${t.wbsCode} ${t.name}`))) : p.tasks
    return narrowed && tasks.length === 0 ? [] : [{ ...p, tasks, taskMatch: narrowed }]
  })
}

export function TimelinePage() {
  const me = useMe()
  const timeline = useTimeline()
  const [params] = useSearchParams()
  const [query, setQuery] = useState(params.get('q') ?? '')
  const [pm, setPm] = useState('')
  const [lateOnly, setLateOnly] = useState(false)
  const [view, setView] = useState<'gantt' | 'table'>('gantt')
  const [zoom, setZoom] = useState<Zoom>('month')
  const [toggled, setToggled] = useState<ReadonlyMap<string, boolean>>(new Map())

  const all = timeline.data ?? []
  const shown = filterProjects(all, useDeferredValue(query), pm, lateOnly)
  const isOpen = (p: Filtered) => toggled.get(p.id) ?? (p.taskMatch || shown.length === 1)
  const setAll = (open: boolean) => setToggled(new Map(shown.map((p) => [p.id, open])))
  const pms = new Map(all.flatMap((p) => (p.pmId ? [[p.pmId, p.pm ?? ''] as const] : [])))
  const managed = all.some((p) => p.pmId === me.id)

  return (
    <>
      <PageHeader title="แผนงาน (Gantt)" detail="ความคืบหน้าจริงมาจากรายงานประจำวันที่ PM อนุมัติแล้ว"
        actions={(
          <>
            <Link className="button" to="baselines">แผนทุกฉบับ</Link>
            {managed && <Link className="button primary" to="baselines/new">สร้างหรือขอปรับแผน</Link>}
          </>
        )} />
      <ErrorNote error={timeline.error} />
      {timeline.isPending && <Loading />}
      {all.length > 0 && (
        <div className="filters">
          <Field label="ค้นหาโครงการหรืองาน"><input type="search" value={query} onChange={(e) => setQuery(e.target.value)} /></Field>
          <Field label="PM">
            <select value={pm} onChange={(e) => setPm(e.target.value)}>
              <option value="">ทุกคน</option>
              {[...pms].map(([id, name]) => <option key={id} value={id}>{name}</option>)}
            </select>
          </Field>
          <label className="check"><input type="checkbox" checked={lateOnly} onChange={(e) => setLateOnly(e.target.checked)} />เฉพาะงานล่าช้า</label>
          <span className="muted count-text">{shown.length} โครงการ</span>
        </div>
      )}
      {all.length > 0 && (
        <div className="toolbar">
          <div className="segmented" role="group" aria-label="รูปแบบการแสดง">
            <button type="button" aria-pressed={view === 'gantt'} onClick={() => setView('gantt')}>Gantt</button>
            <button type="button" aria-pressed={view === 'table'} onClick={() => setView('table')}>ตาราง</button>
          </div>
          {view === 'gantt' && (
            <>
              <div className="segmented" role="group" aria-label="ขนาดช่วงเวลา">
                {([['week', 'สัปดาห์'], ['month', 'เดือน'], ['quarter', 'ไตรมาส']] as const).map(([z, label]) => (
                  <button key={z} type="button" aria-pressed={zoom === z} onClick={() => setZoom(z)}>{label}</button>
                ))}
              </div>
              <button type="button" onClick={() => setAll(true)}>กางทุกโครงการ</button>
              <button type="button" onClick={() => setAll(false)}>ยุบทั้งหมด</button>
            </>
          )}
        </div>
      )}
      {timeline.data && shown.length === 0 && <Empty>{all.length === 0 ? 'ยังไม่มีโครงการที่คุณดูได้' : 'ไม่พบโครงการหรืองานตามตัวกรอง'}</Empty>}
      {shown.length > 0 && view === 'gantt' && (
        <Gantt projects={shown} isOpen={isOpen} zoom={zoom} me={me.id} onToggle={(p) => setToggled(new Map(toggled).set(p.id, !isOpen(p)))} />
      )}
      {shown.length > 0 && view === 'table' && <TaskTable projects={shown} />}
    </>
  )
}

function TaskTable({ projects }: { projects: Project[] }) {
  const { visible, pager } = usePaged(projects.flatMap((p) => p.tasks.map((t) => ({ ...t, project: p.code }))))
  return (
    <>
      {pager}
      <div className="table-wrap">
        <table>
          <thead><tr><th>โครงการ</th><th>งาน</th><th>แผนเริ่มถึงเสร็จ</th><th>เริ่มและเสร็จจริง</th><th className="num">น้ำหนัก</th><th className="num">ตามแผน</th><th className="num">จริง</th><th>สถานะ</th></tr></thead>
          <tbody>
            {visible.map((t) => (
              <tr key={t.id}>
                <td>{t.project}</td>
                <td>{t.seq}. {t.name}<div className="muted">{t.wbsCode}</div></td>
                <td>{formatDate(t.plannedStart)} ถึง {formatDate(t.plannedFinish)}</td>
                <td>{t.actualStart ? `${formatDate(t.actualStart)} ถึง ${t.actualFinish ? formatDate(t.actualFinish) : 'ยังไม่เสร็จ'}` : 'ยังไม่เริ่ม'}</td>
                <td className="num">{formatQty(t.weightPct)}%</td>
                <td className="num">{formatQty(t.plannedPct)}%</td>
                <td className="num strong">{formatQty(t.physicalPct)}%</td>
                <td>{t.isLate && <span className="tag bad">ล่าช้า</span>} {t.isCritical && <span className="tag">งานวิกฤต</span>}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </>
  )
}
