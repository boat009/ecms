import { useState } from 'react'
import { Link } from 'react-router'
import { Table } from '../../components/Table'
import { Empty, ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { docLabel, docPath } from '../../lib/docs'
import { formatDate } from '../../lib/format'
import { usePaged } from '../../lib/usePaged'
import { DocumentStatus, useMyDocuments, whereabouts, type MyDocument } from './documents'

const STAGES: [stage: MyDocument['stage'] | '', label: string, empty: string][] = [
  ['TODO', 'ต้องทำต่อ', 'ไม่มีเอกสารที่ต้องทำต่อ'],
  ['WAITING', 'รอคนอื่น', 'ไม่มีเอกสารที่รอคนอื่น'],
  ['DONE', 'จบแล้ว', 'ยังไม่มีเอกสารที่จบแล้ว'],
  ['', 'ทั้งหมด', 'คุณยังไม่ได้สร้างเอกสาร'],
]

export function MyDocumentsPage() {
  const { data, error } = useMyDocuments()
  const [stage, setStage] = useState<MyDocument['stage'] | ''>()
  const [type, setType] = useState('')
  const [text, setText] = useState('')
  const all = data ?? []
  // เปิดหน้าแล้วเห็นงานที่ค้างก่อน ถ้าไม่มีให้เห็นทั้งหมด
  const current = stage ?? STAGES.find(([s]) => s !== 'DONE' && all.some((d) => d.stage === s))?.[0] ?? ''
  const count = (s: string) => all.filter((d) => !s || d.stage === s).length
  const words = text.toLowerCase().split(/\s+/).filter(Boolean)
  const rows = all.filter((d) => (!current || d.stage === current) && (!type || d.type === type) && words.every((w) => `${d.docNo} ${d.title} ${d.project ?? ''}`.toLowerCase().includes(w)))
  const { visible, pager } = usePaged(rows)
  return (
    <>
      <PageHeader title="เอกสารของฉัน" detail="เอกสารที่คุณสร้าง พร้อมบอกว่าตอนนี้อยู่ที่ใคร" />
      <ErrorNote error={error} />
      {!data && !error && <Loading />}
      {data && (
        <>
          <div className="toolbar">
            <div className="segmented">
              {STAGES.map(([s, label]) => <button key={s} type="button" aria-pressed={current === s} onClick={() => setStage(s)}>{label} {count(s)}</button>)}
            </div>
          </div>
          {all.length > 0 && (
            <div className="filters">
              <Field label="ค้นหา"><input type="search" value={text} onChange={(e) => setText(e.target.value)} /></Field>
              <Field label="ประเภท">
                <select value={type} onChange={(e) => setType(e.target.value)}>
                  <option value="">ทุกประเภท</option>
                  {[...new Set(all.map((d) => d.type))].map((t) => <option key={t} value={t}>{docLabel(t)}</option>)}
                </select>
              </Field>
            </div>
          )}
          {rows.length === 0 && <Empty>{text || type ? 'ไม่พบเอกสารที่ตรงกับตัวกรอง' : STAGES.find(([s]) => s === current)?.[2]}</Empty>}
          {rows.length > 0 && (
            <Table rows={visible} rowKey={(d) => d.id} columns={[
              { head: 'เอกสาร', cell: (d) => <><Link to={docPath(d.type, d.id)}>{d.docNo || 'เปิดเอกสาร'}</Link><div className="muted">{docLabel(d.type)}</div></> },
              { head: 'เรื่อง', cell: (d) => d.title || '-' },
              { head: 'โครงการ', cell: (d) => d.project ?? 'สำนักงานใหญ่' },
              { head: 'สถานะ', cell: (d) => <><DocumentStatus doc={d} />{whereabouts(d) && <div className="muted">{whereabouts(d)}</div>}</> },
              { head: 'สร้างเมื่อ', cell: (d) => <span className="nowrap">{formatDate(d.createdAt)}</span> },
            ]} />
          )}
          {pager}
        </>
      )}
    </>
  )
}
