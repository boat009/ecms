import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Table } from '../../components/Table'
import { Empty, ErrorNote, Field, Loading, PageHeader, Status } from '../../components/ui'
import { formatDate } from '../../lib/format'
import { useSave } from '../../lib/useSave'
import { useRoleName, useToaVersion, useToaVersions } from './settingsData'
import { ToaTable } from './ToaTable'

const OPEN = ['DRAFT', 'PENDING_APPROVAL', 'RETURNED']

export function ToaListPage() {
  const navigate = useNavigate()
  const editable = can(useMe(), 'settings', 'CREATE')
  const { data, error } = useToaVersions()
  const create = useSave(
    (_: null, key) => unwrap(api.POST('/api/v1/settings/toa-versions', { params: { header: { 'Idempotency-Key': key } } })),
    (saved) => void navigate(`${saved.id}/edit`),
  )
  if (error) return <ErrorNote error={error} />
  if (!data) return <Loading />
  const open = data.find((v) => OPEN.includes(v.status))
  const active = data.find((v) => v.status === 'ACTIVE')
  return (
    <>
      <PageHeader title="ตารางอนุมัติ (TOA)" detail={active && `ฉบับที่ใช้อยู่ ${active.docNo} ${active.name}`}
        actions={editable && !open && <button type="button" className="primary" disabled={create.isPending} onClick={() => create.save(null)}>แก้ไขตาราง</button>} />
      <ErrorNote error={create.error} />
      {open && <p className="note warn">มีฉบับใหม่ที่ยังไม่จบ <Link to={open.id}>{open.docNo}</Link> <Status value={open.status} /></p>}
      {active && <ActiveTable id={active.id} />}
      <h2>ทุกฉบับ</h2>
      <Table rows={data} rowKey={(v) => v.id} columns={[
        { head: 'เลขที่', cell: (v) => <Link to={v.id}>{v.docNo}</Link> },
        { head: 'ชื่อฉบับ', cell: (v) => <>{v.name}{v.reason && <div className="muted">{v.reason}</div>}</> },
        { head: 'ใช้ตั้งแต่', cell: (v) => (v.effectiveFrom ? formatDate(v.effectiveFrom) : '-') },
        { head: 'ผู้จัดทำ', cell: (v) => v.createdBy },
        { head: 'สถานะ', cell: (v) => <Status value={v.status} /> },
      ]} />
    </>
  )
}

function ActiveTable({ id }: { id: string }) {
  const roleName = useRoleName()
  const { data, error } = useToaVersion(id)
  const [query, setQuery] = useState('')
  if (error) return <ErrorNote error={error} />
  if (!data) return <Loading />
  const words = query.toLowerCase().split(/\s+/).filter(Boolean)
  const groups = data.groups.filter((g) => {
    const text = `${g.description} ${g.bands.map((b) => `${b.code} ${b.steps.flat().map((s) => roleName(s.role)).join(' ')}`).join(' ')}`.toLowerCase()
    return words.every((w) => text.includes(w))
  })
  return (
    <>
      <div className="filters">
        <Field label="ค้นหาเอกสาร รหัส หรือผู้อนุมัติ"><input type="search" value={query} onChange={(e) => setQuery(e.target.value)} /></Field>
        <span className="muted count-text">{groups.length} จาก {data.groups.length} ชนิดเอกสาร</span>
      </div>
      {groups.length > 0 ? <ToaTable groups={groups} roleName={roleName} /> : <Empty>ไม่พบเอกสารที่ตรงกับคำค้น</Empty>}
    </>
  )
}
