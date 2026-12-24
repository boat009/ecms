import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { useParams, useSearchParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { Empty, ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { monthOf } from '../../lib/dates'
import { formatBaht, formatDate, formatMonth, formatQty, todayInBangkok } from '../../lib/format'

type Kind = Schemas['ReportColumn']['kind']

const MONTHS = 36

const format: Record<Kind, (value: string) => string> = { text: (v) => v, date: formatDate, money: formatBaht, qty: formatQty, percent: (v) => `${formatBaht(v)}%` }
const numeric = (kind: Kind) => kind === 'money' || kind === 'qty' || kind === 'percent'

/** ข้อความยาวต้องมีที่พอบนจอแคบ */
const cellClass = (kind: Kind, value: string | null | undefined) => (numeric(kind) ? 'num' : value && value.length > 8 ? 'wide-name' : '')

const quarterOf = (period: string) => `ไตรมาส ${Math.ceil(Number(period.slice(5, 7)) / 3)} ปี ${Number(period.slice(0, 4)) + 543}`

export function ReportViewPage() {
  const { code = '' } = useParams()
  const [search, setSearch] = useSearchParams()
  const today = todayInBangkok()
  const period = search.get('period') ?? monthOf(today, -1) // เดือนล่าสุดที่ปิดได้
  const projectId = search.get('projectId') ?? ''
  const list = useQuery({ queryKey: ['report-list'], queryFn: () => unwrap(api.GET('/api/v1/reports')) })
  const projects = useQuery({ queryKey: ['projects'], queryFn: () => unwrap(api.GET('/api/v1/projects')) })
  const query = { period, ...(projectId && { projectId }) }
  const { data: r, error, isPlaceholderData } = useQuery({ queryKey: ['report', code, query], queryFn: () => unwrap(api.GET('/api/v1/reports/{code}', { params: { path: { code }, query } })), placeholderData: keepPreviousData })
  const info = list.data?.find((x) => x.code === code)
  const set = (change: Record<string, string>) => setSearch(Object.entries({ ...query, ...change }).filter(([, v]) => v), { replace: true })
  const scope = info?.quarterly ? quarterOf(period) : `งวด ${formatMonth(period)}`
  const project = projects.data?.find((p) => p.id === projectId)
  return (
    <div className="report stack">
      <PageHeader title={info?.title ?? 'รายงาน'} detail={<>{scope}{project && ` โครงการ ${project.code} ${project.name}`} {r && <span className={`tag ${r.closed ? 'ok' : 'warn'}`}>{r.closed ? 'งวดปิดแล้ว' : 'เบื้องต้น งวดยังไม่ปิด'}</span>}</>}
        actions={
          <>
            <button type="button" onClick={() => window.print()}>พิมพ์หรือบันทึก PDF</button>
            <a className="button primary" href={`/api/v1/reports/${code}/file?${new URLSearchParams(query)}`} download>ดาวน์โหลด Excel</a>
          </>
        } />
      <div className="filters">
        <Field label={info?.quarterly ? 'เดือนในไตรมาส' : 'งวดบัญชี'}>
          <select value={period} onChange={(e) => set({ period: e.target.value })}>
            {Array.from({ length: MONTHS }, (_, i) => monthOf(today, -i)).map((m) => <option key={m} value={m}>{formatMonth(m)}</option>)}
          </select>
        </Field>
        {info?.byProject && (
          <Field label="โครงการ">
            <select value={projectId} onChange={(e) => set({ projectId: e.target.value })}>
              <option value="">ทุกโครงการที่ดูได้</option>
              {projects.data?.map((p) => <option key={p.id} value={p.id}>{p.code} {p.name}</option>)}
            </select>
          </Field>
        )}
      </div>
      <ErrorNote error={error} />
      {!r && !error && <Loading />}
      {!error && r?.tables.map((t, i) => <ReportTable key={i} table={t} stale={isPlaceholderData} />)}
    </div>
  )
}

function ReportTable({ table: t, stale }: { table: Schemas['ReportTable']; stale: boolean }) {
  const show = (value: string | null | undefined, kind: Kind) => (value === null || value === undefined ? '' : <span className={value.startsWith('-') && numeric(kind) ? 'over' : ''}>{format[kind](value)}</span>)
  return (
    <section className="stack" aria-busy={stale}>
      {t.title && <h2>{t.title}</h2>}
      {t.rows.length === 0 && <Empty>ไม่มีข้อมูลในงวดนี้</Empty>}
      {t.rows.length > 0 && (
        <div className="table-wrap">
          <table>
            <thead><tr>{t.columns.map((c) => <th key={c.label} className={numeric(c.kind) ? 'num' : ''}>{c.label}</th>)}</tr></thead>
            <tbody>{t.rows.map((row, i) => <tr key={i}>{t.columns.map((c, n) => <td key={c.label} className={cellClass(c.kind, row[n])}>{show(row[n], c.kind)}</td>)}</tr>)}</tbody>
            {t.total && <tfoot><tr>{t.columns.map((c, n) => <td key={c.label} className={numeric(c.kind) ? 'num' : ''}>{n === 0 ? 'รวม' : show(t.total?.[n], c.kind)}</td>)}</tr></tfoot>}
          </table>
        </div>
      )}
      {t.note && <p className="muted">{t.note}</p>}
    </section>
  )
}
