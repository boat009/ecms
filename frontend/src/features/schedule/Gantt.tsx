import { useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode } from 'react'
import { Link } from 'react-router'
import type { Schemas } from '../../api/client'
import { dayNumber, dayToDate, monthStarts } from '../../lib/dates'
import { formatDate, formatQty, todayInBangkok } from '../../lib/format'

type Project = Schemas['TimelineProject']
type Task = Schemas['TimelineTask']
export type Zoom = 'week' | 'month' | 'quarter'
type Row = { kind: 'project'; project: Project } | { kind: 'task'; task: Task }

const DAY_WIDTH: Record<Zoom, number> = { week: 14, month: 5, quarter: 2 }
const ROW = 46
const HEAD = 48
/** วาดเฉพาะแถวที่เห็นกับแถวสำรองรอบ ๆ แผนหลายหมื่นงานจึงเลื่อนได้ลื่น */
const CHUNK = 15
const DRAWN = 75

const month = new Intl.DateTimeFormat('th-TH', { month: 'short', year: '2-digit', timeZone: 'UTC' })

interface Props<P extends Project> {
  projects: P[]
  isOpen: (project: P) => boolean
  onToggle: (project: P) => void
  zoom: Zoom
  /** ผู้ใช้ปัจจุบัน ใช้แสดงลิงก์สร้างแผนให้ PM ของโครงการ */
  me: string
}

export function Gantt<P extends Project>({ projects, isOpen, onToggle, zoom, me }: Props<P>) {
  const box = useRef<HTMLDivElement>(null)
  const [first, setFirst] = useState(0)
  const [tip, setTip] = useState<{ row: Row; left: number; top: number } | null>(null)

  const today = dayNumber(todayInBangkok())
  const days = projects.flatMap((p) => [p.plannedStart, p.plannedFinish, p.deliveryDate].flatMap((d) => (d ? [dayNumber(d)] : [])))
  const months = monthStarts(Math.min(today, ...days) - 7, Math.max(today, ...days) + 45)
  const start = months[0] ?? today
  const width = DAY_WIDTH[zoom]
  const x = (day: number) => (day - start) * width
  const total = x(months.at(-1) ?? today)
  const todayX = x(today) + width / 2

  const rows = projects.flatMap((p): (Row & { open?: boolean; toggle?: () => void })[] => {
    const open = isOpen(p)
    const head = { kind: 'project' as const, project: p, open, toggle: () => onToggle(p) }
    return open ? [head, ...p.tasks.map((task) => ({ kind: 'task' as const, task }))] : [head]
  })
  const from = Math.max(0, Math.min(first, rows.length - 1) - CHUNK)

  const showToday = () => {
    const el = box.current
    if (el) el.scrollLeft = todayX - (el.clientWidth - (el.querySelector<HTMLElement>('.gantt-name')?.offsetWidth ?? 0)) / 3
  }
  useLayoutEffect(showToday, [todayX])

  const bar = (row: Row, label: string, content: ReactNode, style: CSSProperties, className: string) => (
    <div className={`gantt-bar ${className}`} style={style} tabIndex={0} role="img" aria-label={label}
      onPointerEnter={(e) => setTip({ row, left: e.clientX, top: e.currentTarget.getBoundingClientRect().bottom })}
      onPointerLeave={() => setTip(null)}
      onFocus={(e) => {
        const el = e.currentTarget
        // รอให้เบราว์เซอร์เลื่อนแท่งเข้ามาในจอก่อน เพราะการเลื่อนปิดคำอธิบาย
        requestAnimationFrame(() => {
          const r = el.getBoundingClientRect()
          const name = box.current?.querySelector('.gantt-name')?.getBoundingClientRect().right ?? 0
          if (document.activeElement === el) setTip({ row, left: Math.max(r.left, name), top: r.bottom })
        })
      }}
      onBlur={() => setTip(null)}>
      {content}
    </div>
  )

  return (
    <>
      <div className="gantt-legend">
        <span><i className="swatch track" />ช่วงตามแผน</span>
        <span><i className="swatch done" />คืบหน้าจริง</span>
        <span><i className="swatch critical" />งานวิกฤต เลื่อนแล้ววันจบเลื่อนตาม</span>
        <span><i className="swatch today" />วันนี้</span>
        <span><i className="swatch delivery" />วันส่งมอบ</span>
        <button type="button" onClick={showToday}>ไปที่วันนี้</button>
      </div>
      <div className="gantt" ref={box} role="table" aria-label="แผนงานทุกโครงการ" aria-rowcount={rows.length + 1} tabIndex={0}
        onScroll={(e) => { setTip(null); setFirst(Math.floor(e.currentTarget.scrollTop / ROW / CHUNK) * CHUNK) }}
        onKeyDown={(e) => { if (e.key === 'Escape') setTip(null) }}>
        <div className="gantt-body" style={{ width: `calc(var(--name) + ${total}px)`, height: HEAD + rows.length * ROW }}>
          <div className="gantt-head" role="row" aria-rowindex={1} style={{ height: HEAD }}>
            <div className="gantt-name" role="columnheader">โครงการและงาน</div>
            <div className="gantt-scale" role="columnheader" aria-label="ช่วงเวลา">
              {months.slice(0, -1).map((m) => <span key={m} style={{ left: x(m) }}>{month.format(m * 86_400_000)}</span>)}
              {zoom === 'week' && Array.from({ length: Math.ceil(total / width / 7) }, (_, i) => start + ((11 - (start % 7)) % 7) + i * 7).filter((d) => x(d) < total)
                .map((d) => <small key={d} style={{ left: x(d) }}>{Number(dayToDate(d).slice(8))}</small>)}
            </div>
          </div>
          <div className="gantt-grid" aria-hidden="true" style={{ top: HEAD }}>
            {months.map((m) => <i key={m} style={{ left: x(m) }} />)}
            <i className="today" style={{ left: todayX }} />
          </div>
          {rows.slice(from, from + DRAWN).map((row, i) => {
            const index = from + i
            const line = { role: 'row', 'aria-rowindex': index + 2, style: { top: HEAD + index * ROW, height: ROW } }
            if (row.kind === 'task') {
              const t = row.task
              const left = x(dayNumber(t.plannedStart))
              return (
                <div key={t.id} {...line} className="gantt-row">
                  <div className="gantt-name task" role="rowheader">
                    <span className="name" title={t.name}>{t.seq}. {t.name}</span>
                    <span className="sub">{t.isLate && <b className="over">ล่าช้า </b>}จริง {formatQty(t.physicalPct)}% แผน {formatQty(t.plannedPct)}%{t.isCritical && ' · วิกฤต'}</span>
                  </div>
                  <div className="gantt-cell" role="cell">
                    {bar(row, `${t.name} แผน ${formatDate(t.plannedStart)} ถึง ${formatDate(t.plannedFinish)} จริง ${formatQty(t.physicalPct)}%`,
                      <i style={{ width: `${t.physicalPct}%` }} />, { left, width: x(dayNumber(t.plannedFinish) + 1) - left }, t.isCritical ? 'critical' : '')}
                  </div>
                </div>
              )
            }
            const p = row.project
            const left = p.plannedStart ? x(dayNumber(p.plannedStart)) : 0
            return (
              <div key={p.id} {...line} className="gantt-row project">
                <div className="gantt-name" role="rowheader">
                  <button type="button" className="caret" aria-expanded={row.open} disabled={p.tasks.length === 0} onClick={row.toggle}>
                    <span aria-hidden="true">{row.open ? '▾' : '▸'}</span>
                    <span className="name" title={p.name}>{p.code} {p.name}</span>
                    <span className="sub">
                      {p.lateTasks > 0 && <b className="over">ล่าช้า {p.lateTasks} งาน </b>}
                      {p.baselineId ? `จริง ${formatQty(p.physicalPct)}% แผน ${formatQty(p.plannedPct)}%` : 'ยังไม่มีแผน'}
                    </span>
                  </button>
                  {p.baselineId && <Link to={`/timeline/baselines/${p.baselineId}`} aria-label={`แผนฉบับที่ ${p.revision} ของ ${p.code}`}>R{p.revision}</Link>}
                  {!p.baselineId && p.pmId === me && <Link to={`/timeline/baselines/new?projectId=${p.id}`}>สร้างแผน</Link>}
                </div>
                <div className="gantt-cell" role="cell">
                  {p.plannedStart && p.plannedFinish && bar(row, `${p.code} แผน ${formatDate(p.plannedStart)} ถึง ${formatDate(p.plannedFinish)} จริง ${formatQty(p.physicalPct)}%`,
                    <i style={{ width: `${p.physicalPct}%` }} />, { left, width: x(dayNumber(p.plannedFinish) + 1) - left }, 'summary')}
                  {p.deliveryDate && <i className="delivery" style={{ left: x(dayNumber(p.deliveryDate) + 1) }} />}
                </div>
              </div>
            )
          })}
        </div>
      </div>
      {tip && <Tip {...tip} />}
    </>
  )
}

function Tip({ row, left, top }: { row: Row; left: number; top: number }) {
  const lines = row.kind === 'task'
    ? [
        ['แผน', `${formatDate(row.task.plannedStart)} ถึง ${formatDate(row.task.plannedFinish)}`],
        ['จริง', row.task.actualStart ? `${formatDate(row.task.actualStart)} ถึง ${row.task.actualFinish ? formatDate(row.task.actualFinish) : 'ยังไม่เสร็จ'}` : 'ยังไม่เริ่ม'],
        ['คืบหน้า', `จริง ${formatQty(row.task.physicalPct)}% แผน ${formatQty(row.task.plannedPct)}%`],
        ['น้ำหนัก', `${formatQty(row.task.weightPct)}% ของโครงการ`],
        ['WBS', row.task.wbsCode],
      ]
    : [
        ['PM', row.project.pm ?? 'ยังไม่มอบหมาย'],
        ['แผน', row.project.plannedStart && row.project.plannedFinish ? `${formatDate(row.project.plannedStart)} ถึง ${formatDate(row.project.plannedFinish)}` : '-'],
        ['ส่งมอบ', row.project.deliveryDate ? formatDate(row.project.deliveryDate) : '-'],
        ['คืบหน้า', `จริง ${formatQty(row.project.physicalPct)}% แผน ${formatQty(row.project.plannedPct)}%`],
      ]
  return (
    <div className="gantt-tip" role="tooltip" style={{ left: `min(${left}px, calc(100vw - 300px))`, top: `min(${top + 6}px, calc(100dvh - 190px))` }}>
      <b>{row.kind === 'task' ? row.task.name : `${row.project.code} ${row.project.name}`}</b>
      {lines.map(([label, value]) => <div key={label}><span>{label}</span>{value}</div>)}
    </div>
  )
}
