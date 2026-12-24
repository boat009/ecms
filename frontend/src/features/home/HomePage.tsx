import { useQuery } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { Link } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Table } from '../../components/Table'
import { ErrorNote, Flags, Loading, PageHeader, Status } from '../../components/ui'
import { docPath, notificationPath } from '../../lib/docs'
import { formatBaht, formatDate, formatDateTime, formatQty, todayInBangkok } from '../../lib/format'
import { AuditProblem, useAuditStatus } from '../audit/status'
import { CARDS, QUICK } from './cards'
import { DocumentRow, useMyDocuments } from './documents'

const SHOWN = 5

export function HomePage() {
  const me = useMe()
  const home = useQuery({ queryKey: ['home'], queryFn: () => unwrap(api.GET('/api/v1/home')) })
  const audit = useAuditStatus(can(me, 'audit_log', 'READ'))
  const quick = QUICK.filter((q) => can(me, q.resource, 'CREATE')).slice(0, 4)
  return (
    <>
      <PageHeader title={`สวัสดี ${me.name}`} detail={`${formatDate(todayInBangkok())} · ${me.roles.map((r) => r.name).join(', ')}`}
        actions={quick.length > 0 && quick.map((q) => <Link key={q.path} className="button" to={q.path}>{q.label}</Link>)} />
      {audit.data && <AuditProblem status={audit.data} />}
      <ErrorNote error={home.error} />
      {home.isPending && <Loading />}
      {!!home.data?.cards.length && <ul className="kpis" aria-label="ตัวเลขสำคัญ">{home.data.cards.map((c) => <Kpi key={c.code} card={c} />)}</ul>}
      <div className="compare">
        <Waiting />
        <Unfinished />
      </div>
      {!!home.data?.projects.length && <Projects rows={home.data.projects} />}
      <Notices />
    </>
  )
}

function Kpi({ card }: { card: Schemas['Home']['cards'][number] }) {
  const info = CARDS[card.code]
  return (
    <li>
      <Link to={info.path} className={info.attention && Number(card.value) > 0 ? 'attention' : ''}>
        <span>{info.label}</span>
        {card.value === null ? <small>ยังไม่มีข้อมูลจากการปิดงวด</small> : <b>{info.money ? formatBaht(card.value) : formatQty(card.value)} <small>{info.money ? 'บาท' : info.percent ? '%' : info.unit}</small></b>}
      </Link>
    </li>
  )
}

function Section({ title, more, empty, children }: { title: string; more: { path: string; label: string }; empty?: string | false | undefined; children?: ReactNode }) {
  return (
    <section className="card home-list">
      <header><h2>{title}</h2><Link to={more.path}>{more.label}</Link></header>
      {empty ? <p className="muted">{empty}</p> : children}
    </section>
  )
}

function Waiting() {
  const inbox = useQuery({ queryKey: ['approvals'], queryFn: () => unwrap(api.GET('/api/v1/approvals')) })
  const rows = inbox.data ?? []
  return (
    <Section title={`รอคุณอนุมัติ${rows.length ? ` ${rows.length} ใบ` : ''}`} more={{ path: '/approvals', label: 'ดูทั้งหมด' }} empty={inbox.data && rows.length === 0 && 'ไม่มีเอกสารรอคุณอนุมัติ'}>
      <ErrorNote error={inbox.error} />
      <ul>
        {rows.slice(0, SHOWN).map((i) => (
          <li key={i.id}>
            <div><Link to={docPath(i.docType, i.docId)}>{i.docNo}</Link> <Flags tags={i.tags} /><div className="muted">{i.title}</div></div>
            <div className="aside">{Number(i.amount) !== 0 && <>{formatBaht(i.amount)} บาท</>}<div className="muted">รอตั้งแต่ {formatDate(i.waitingFrom)}</div></div>
          </li>
        ))}
      </ul>
    </Section>
  )
}

function Unfinished() {
  const docs = useMyDocuments()
  const rows = (docs.data ?? []).filter((d) => d.stage !== 'DONE')
  return (
    <Section title="เอกสารของฉันที่ยังไม่จบ" more={{ path: '/my-documents', label: 'ดูทั้งหมด' }} empty={docs.data && rows.length === 0 && 'ไม่มีเอกสารค้าง'}>
      <ErrorNote error={docs.error} />
      <ul>{rows.slice(0, SHOWN).map((d) => <DocumentRow key={d.id} doc={d} />)}</ul>
    </Section>
  )
}

function Projects({ rows }: { rows: Schemas['Home']['projects'] }) {
  const budget = rows.some((p) => p.usedPct !== null)
  return (
    <section className="stack">
      <h2>โครงการ เรียงตามวันส่งมอบ</h2>
      <Table rows={rows} rowKey={(p) => p.id} columns={[
        { head: 'โครงการ', cell: (p) => <><Link to={`/projects/${p.id}`}>{p.code}</Link> {p.name}{p.status !== 'ACTIVE' && <> <Status value={p.status} /></>}</> },
        { head: 'PM', cell: (p) => p.pm ?? 'ยังไม่มอบหมาย' },
        { head: 'วันส่งมอบ', cell: (p) => (p.deliveryDate ? <>{formatDate(p.deliveryDate)}{p.deliveryDate < todayInBangkok() && <> <span className="tag bad">เลยกำหนด</span></>}</> : '-') },
        budget && { head: 'ใช้งบแล้ว', cell: (p) => (p.usedPct === null ? '-' : <Used pct={Number(p.usedPct)} />) },
        budget && { head: 'งบคงเหลือ (บาท)', num: true, cell: (p) => (p.remaining === null ? '-' : <span className={Number(p.remaining) < 0 ? 'over' : ''}>{formatBaht(p.remaining)}</span>) },
      ]} />
    </section>
  )
}

const Used = ({ pct }: { pct: number }) => (
  <div className="used"><i className={pct >= 90 ? 'high' : ''} aria-hidden="true"><b style={{ width: `${Math.min(pct, 100)}%` }} /></i>{formatQty(String(pct))}%</div>
)

function Notices() {
  const notices = useQuery({ queryKey: ['notifications'], queryFn: () => unwrap(api.GET('/api/v1/notifications')) })
  const unread = notices.data?.items.filter((n) => !n.read) ?? []
  if (unread.length === 0) return null
  return (
    <Section title="แจ้งเตือนที่ยังไม่อ่าน" more={{ path: '/notifications', label: 'ดูทั้งหมด' }}>
      <ul>
        {unread.slice(0, SHOWN).map((n) => {
          const path = notificationPath(n)
          return <li key={n.id}><div>{path ? <Link to={path}>{n.title}</Link> : n.title}</div><div className="aside muted">{formatDateTime(n.createdAt)}</div></li>
        })}
      </ul>
    </Section>
  )
}

