import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { ItemLines, useItemLines } from '../../components/ItemLines'
import { ProjectWbsFields } from '../../components/ProjectWbs'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { formatQty } from '../../lib/format'
import { useStock } from '../../lib/useItems'
import { useSave } from '../../lib/useSave'
import { useMaterialRequisition } from './materialRequisitionData'

export function MaterialRequisitionFormPage() {
  const { id } = useParams()
  const existing = useMaterialRequisition(id)
  if (existing.error) return <ErrorNote error={existing.error} />
  if (id && !existing.data) return <Loading />
  return <MaterialRequisitionForm existing={existing.data} />
}

function MaterialRequisitionForm({ existing }: { existing: Schemas['MR'] | undefined }) {
  const navigate = useNavigate()
  const [place, setPlace] = useState({ projectId: existing?.projectId ?? '', wbsId: existing?.wbsId ?? '' })
  const [neededBy, setNeededBy] = useState(existing?.neededBy ?? '')
  const [purpose, setPurpose] = useState(existing?.purpose ?? '')
  const lines = useItemLines(existing?.lines)
  const stock = useStock()
  const options = stock.data?.map((s) => ({ id: s.itemId, unit: s.unit, label: `${s.itemCode} ${s.itemName}` })) ?? []
  const { save, isPending, error, fields } = useSave(
    (body: Schemas['MRInput'], key) =>
      existing
        ? unwrap(api.PUT('/api/v1/material-requisitions/{id}', { params: { path: { id: existing.id } }, body: { ...body, version: existing.version } }))
        : unwrap(api.POST('/api/v1/material-requisitions', { params: { header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`/material-requisitions/${saved.id}`),
  )
  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${existing.docNo}` : 'สร้างใบเบิกจากคลัง HQ'} detail="เลือกได้เฉพาะวัสดุที่มีในคลัง HQ ถ้าไม่มีให้เปิดใบขอซื้อหน้างาน" />
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save({ ...place, neededBy, purpose, lines: lines.value }) }}>
        <ErrorNote error={stock.error ?? error} />
        <div className="grid">
          <ProjectWbsFields value={place} onChange={setPlace} fields={fields} />
          <Field label="วันที่ต้องการใช้" error={fields.neededBy}><input type="date" value={neededBy} onChange={(e) => setNeededBy(e.target.value)} required /></Field>
          <Field label="วัตถุประสงค์" error={fields.purpose}><input value={purpose} onChange={(e) => setPurpose(e.target.value)} required /></Field>
        </div>
        <ItemLines state={lines} options={options} fields={fields} note={(itemId, qty) => {
          const row = stock.data?.find((s) => s.itemId === itemId)
          return row?.available && <p className={`line-note ${Number(qty) > Number(row.available) ? 'field-error' : 'muted'}`}>คลัง HQ พร้อมจ่าย {formatQty(row.available)} {row.unit}</p>
        }} />
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !lines.complete || !place.wbsId || !neededBy}>บันทึกฉบับร่าง</button>
          <Link className="button" to={existing ? `/material-requisitions/${existing.id}` : '/material-requisitions'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
