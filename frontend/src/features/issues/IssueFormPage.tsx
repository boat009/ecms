import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { ItemLines, useItemLines } from '../../components/ItemLines'
import { ProjectWbsFields } from '../../components/ProjectWbs'
import { ErrorNote, Field, PageHeader } from '../../components/ui'
import { formatQty, todayInBangkok } from '../../lib/format'
import { useSiteStock } from '../../lib/useItems'
import { useSave } from '../../lib/useSave'

export function IssueFormPage() {
  const navigate = useNavigate()
  const [place, setPlace] = useState({ projectId: '', wbsId: '' })
  const [documentDate, setDocumentDate] = useState(todayInBangkok())
  const [issuedTo, setIssuedTo] = useState('')
  const lines = useItemLines()
  const stock = useSiteStock(place.projectId, place.wbsId)
  const { save, isPending, error, fields } = useSave(
    (body: Schemas['IssueInput'], key) => unwrap(api.POST('/api/v1/material-issues', { params: { header: { 'Idempotency-Key': key } }, body })),
    () => void navigate('/material-issues'),
  )
  return (
    <>
      <PageHeader title="บันทึกเบิกใช้" detail="ของออกจากสต็อกทันทีที่บันทึก และแก้ไขภายหลังไม่ได้" />
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save({ ...place, documentDate, issuedTo, lines: lines.value }) }}>
        <ErrorNote error={stock.error ?? error} />
        <div className="grid">
          <ProjectWbsFields value={place} onChange={setPlace} fields={fields} />
          <Field label="วันที่เบิก" error={fields.documentDate}><input type="date" max={todayInBangkok()} value={documentDate} onChange={(e) => setDocumentDate(e.target.value)} required /></Field>
          <Field label="จ่ายให้ (ชื่อหรือทีมช่าง)" error={fields.issuedTo}><input value={issuedTo} onChange={(e) => setIssuedTo(e.target.value)} required /></Field>
        </div>
        {stock.empty && <p className="note warn">WBS นี้ไม่มีของพร้อมเบิกในคลังไซต์</p>}
        <ItemLines state={lines} options={stock.options} fields={fields} note={(itemId, qty) => {
          const row = stock.rows.find((s) => s.itemId === itemId)
          return row?.available && <p className={`line-note ${Number(qty) > Number(row.available) ? 'field-error' : 'muted'}`}>พร้อมเบิก {formatQty(row.available)} {row.unit}</p>
        }} />
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !lines.complete || !place.wbsId || !issuedTo.trim()}>บันทึกเบิกใช้</button>
          <Link className="button" to="/material-issues">ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
