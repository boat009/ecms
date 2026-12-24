import { keepPreviousData, useInfiniteQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Table } from '../../components/Table'
import { Empty, ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { docLabel, docPath, hasDocPage } from '../../lib/docs'
import { formatDate, formatDateTime } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { actionLabel, detailItems } from './labels'
import { AuditProblem, useAuditStatus } from './status'

type Entry = Schemas['AuditEntry']

const FILTERS = ['q', 'from', 'to', 'action', 'entityType'] as const
const time = new Intl.DateTimeFormat('th-TH', { timeStyle: 'medium', timeZone: 'Asia/Bangkok' })

export function AuditLogPage() {
  const [params, setParams] = useSearchParams()
  const query = Object.fromEntries(FILTERS.flatMap((k) => { const v = params.get(k); return v ? [[k, v]] : [] }))
  const status = useAuditStatus()
  const log = useInfiniteQuery({
    queryKey: ['audit-log', query],
    queryFn: ({ pageParam }) => unwrap(api.GET('/api/v1/audit-log', { params: { query: { ...query, ...(pageParam ? { before: pageParam } : {}) } } })),
    initialPageParam: 0,
    getNextPageParam: (page) => page.next,
    placeholderData: keepPreviousData,
  })
  const set = (key: string, value: string) => setParams((p) => { if (value) p.set(key, value); else p.delete(key); return p }, { replace: true })
  const rows = log.data?.pages.flatMap((p) => p.entries) ?? []
  const names = Object.assign({}, ...(log.data?.pages.map((p) => p.names) ?? [])) as Record<string, string>
  const filtered = Object.keys(query).length > 0
  return (
    <>
      <PageHeader title="Audit Log" detail="บันทึกทุกการเปลี่ยนแปลง แก้หรือลบไม่ได้ เก็บ 10 ปี" />
      <ErrorNote error={status.error ?? log.error} />
      {status.data && <StatusCard status={status.data} />}
      <div className="filters">
        <Search key={params.get('q')} value={params.get('q') ?? ''} onSearch={(v) => set('q', v)} />
        <Field label="การกระทำ">
          <select value={params.get('action') ?? ''} onChange={(e) => set('action', e.target.value)}>
            <option value="">ทุกการกระทำ</option>
            {options(status.data?.filters.actions, actionLabel)}
          </select>
        </Field>
        <Field label="ประเภท">
          <select value={params.get('entityType') ?? ''} onChange={(e) => set('entityType', e.target.value)}>
            <option value="">ทุกประเภท</option>
            {options(status.data?.filters.entityTypes, docLabel)}
          </select>
        </Field>
        <div className="date-range">
          <Field label="ตั้งแต่วันที่"><input type="date" value={params.get('from') ?? ''} max={params.get('to') ?? undefined} onChange={(e) => set('from', e.target.value)} /></Field>
          <Field label="ถึงวันที่"><input type="date" value={params.get('to') ?? ''} min={params.get('from') ?? undefined} onChange={(e) => set('to', e.target.value)} /></Field>
        </div>
        {filtered && <button type="button" onClick={() => setParams({}, { replace: true })}>ล้างตัวกรอง</button>}
      </div>
      {log.isPending && <Loading />}
      {log.data && rows.length === 0 && <Empty>{filtered ? 'ไม่พบรายการที่ตรงกับตัวกรอง' : 'ยังไม่มีรายการ'}</Empty>}
      {rows.length > 0 && (
        <Table rows={rows} rowKey={(x) => x.seq} columns={[
          { head: 'เวลา', cell: (x) => <span className="nowrap">{formatDate(x.occurredAt)}<div className="muted">{time.format(new Date(x.occurredAt))}</div></span> },
          { head: 'ผู้ทำรายการ', cell: (x) => x.actor },
          { head: 'การกระทำ', cell: (x) => <span className={`tag ${x.action === 'DENIED' ? 'bad' : ''}`}>{actionLabel(x.action)}</span> },
          { head: 'อ้างอิง', cell: (x) => <Reference entry={x} /> },
          { head: 'รายละเอียด', cell: (x) => <Detail entry={x} names={names} /> },
        ]} />
      )}
      {log.hasNextPage && <button type="button" className="fit" disabled={log.isFetchingNextPage} onClick={() => log.fetchNextPage()}>{log.isFetchingNextPage ? 'กำลังโหลด' : 'แสดงรายการก่อนหน้านี้'}</button>}
    </>
  )
}

const options = (values: string[] = [], label: (v: string) => string) =>
  values.map((v) => ({ v, text: label(v) })).sort((a, b) => a.text.localeCompare(b.text, 'th')).map(({ v, text }) => <option key={v} value={v}>{text}</option>)

function Search({ value, onSearch }: { value: string; onSearch: (value: string) => void }) {
  const [text, setText] = useState(value)
  return (
    <form className="search" role="search" onSubmit={(e) => { e.preventDefault(); onSearch(text.trim()) }}>
      <Field label="ค้นหาชื่อคนหรือเลขที่เอกสาร"><input type="search" value={text} onChange={(e) => { setText(e.target.value); if (!e.target.value) onSearch('') }} /></Field>
      <button type="submit">ค้นหา</button>
    </form>
  )
}

function StatusCard({ status: s }: { status: Schemas['AuditStatus'] }) {
  const verify = useAction(() => unwrap(api.POST('/api/v1/audit-log/verify')))
  const waiting = s.entries - s.copiedTo
  return (
    <>
      <AuditProblem status={s} />
      <ErrorNote error={verify.error} />
      <section className="card audit-status" aria-label="ความครบถ้วนของข้อมูล">
        <dl>
          <div><dt>Hash Chain</dt><dd>{!s.checkedAt ? <span className="tag warn">ยังไม่เคยตรวจ</span> : s.brokenSeq ? <span className="tag bad">พบปัญหาที่รายการ {s.brokenSeq}</span> : <span className="tag ok">ครบถ้วน</span>}</dd></div>
          <div><dt>ตรวจล่าสุด</dt><dd>{s.checkedAt ? formatDateTime(s.checkedAt) : '-'}</dd></div>
          <div><dt>สำเนาที่แก้ไม่ได้ (WORM)</dt><dd>{s.copiedTo > 0 ? `ถึงรายการ ${s.copiedTo.toLocaleString('th-TH')}` : 'ยังไม่มีสำเนา'}{waiting > 0 && s.copiedTo > 0 && <div className="muted">รอส่งรอบถัดไป {waiting.toLocaleString('th-TH')} รายการ</div>}</dd></div>
          <div><dt>จำนวนรายการทั้งหมด</dt><dd>{s.entries.toLocaleString('th-TH')}</dd></div>
        </dl>
        <button type="button" disabled={s.checking || verify.isPending} onClick={() => verify.mutate(undefined)}>{s.checking ? 'กำลังตรวจ' : 'ตรวจตอนนี้'}</button>
      </section>
    </>
  )
}

function Reference({ entry: x }: { entry: Entry }) {
  const me = useMe()
  if (x.entityType === 'REQUEST') return <span className="hash">{x.entityId.replace('/api/v1', '')}</span>
  const linked = hasDocPage(x.entityType) && x.docNo && /^[0-9a-f-]{36}$/.test(x.entityId) && (x.entityType !== 'USER' || can(me, 'settings', 'READ'))
  return (
    <div className="wide-name">
      {linked ? <Link to={docPath(x.entityType, x.entityId)}>{x.docNo}</Link> : x.docNo ?? (/^[0-9a-f-]{36}$/.test(x.entityId) ? docLabel(x.entityType) : x.entityId)}
      <div className="muted">{docLabel(x.entityType)}</div>
    </div>
  )
}

function Detail({ entry: x, names }: { entry: Entry; names: Record<string, string> }) {
  const denied = x.action === 'DENIED'
  const items = denied ? [] : detailItems(x.detail, names)
  return (
    <div className="audit-detail">
      {denied && <div>{String(x.detail.message)} <span className="muted">({String(x.detail.code)})</span></div>}
      {items.length > 0 && <div>{items.map(([k, v]) => <span key={k}><span className="muted">{k}</span> {v}</span>)}</div>}
      <details>
        <summary>หลักฐานรายการ {x.seq}</summary>
        <dl>
          <div><dt>Hash</dt><dd className="hash">{x.hash}</dd></div>
          <div><dt>Hash ของรายการก่อนหน้า</dt><dd className="hash">{x.prevHash || 'รายการแรก'}</dd></div>
          {x.requestId && <div><dt>รหัสคำขอ</dt><dd className="hash">{x.requestId}</dd></div>}
        </dl>
      </details>
    </div>
  )
}
