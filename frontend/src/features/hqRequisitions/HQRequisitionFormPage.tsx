import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { ItemLines, useItemLines } from '../../components/ItemLines'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { formatQty } from '../../lib/format'
import { useConsumables, useStock } from '../../lib/useItems'
import { useSave } from '../../lib/useSave'
import { useHQRequisition } from './hqRequisitionData'

export function HQRequisitionFormPage() {
  const { id } = useParams()
  const existing = useHQRequisition(id)
  if (existing.error) return <ErrorNote error={existing.error} />
  if (id && !existing.data) return <Loading />
  return <HQRequisitionForm existing={existing.data} />
}

function HQRequisitionForm({ existing }: { existing: Schemas['HQRequisition'] | undefined }) {
  const navigate = useNavigate()
  const [neededBy, setNeededBy] = useState(existing?.neededBy ?? '')
  const [purpose, setPurpose] = useState(existing?.purpose ?? '')
  const lines = useItemLines(existing?.lines)
  const items = useConsumables()
  const stock = useStock()
  const { save, isPending, error, fields } = useSave(
    (body: Schemas['HQRequisitionInput'], key) =>
      existing
        ? unwrap(api.PUT('/api/v1/hq-requisitions/{id}', { params: { path: { id: existing.id } }, body: { ...body, version: existing.version } }))
        : unwrap(api.POST('/api/v1/hq-requisitions', { params: { header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`/hq-requisitions/${saved.id}`),
  )
  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${existing.docNo}` : 'สร้างใบขอซื้อเติมคลัง'} detail="ระบบใช้ราคาอ้างอิงของรหัสสินค้าเลือกเส้นทางอนุมัติ TOA #1H" />
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save({ neededBy, purpose, lines: lines.value }) }}>
        <ErrorNote error={items.error ?? stock.error ?? error} />
        <div className="grid">
          <Field label="วันที่ต้องการใช้" error={fields.neededBy}><input type="date" value={neededBy} onChange={(e) => setNeededBy(e.target.value)} required /></Field>
          <Field label="วัตถุประสงค์" error={fields.purpose}><input value={purpose} onChange={(e) => setPurpose(e.target.value)} required /></Field>
        </div>
        <ItemLines state={lines} options={items.options} fields={fields} note={(itemId) => {
          const row = stock.data?.find((s) => s.itemId === itemId)
          return (
            <p className="line-note muted">
              {row?.available ? `คลัง HQ พร้อมจ่าย ${formatQty(row.available)} ${row.unit}` : 'ยังไม่มีของในคลัง HQ'}
              {row?.reorderPoint && ` จุดสั่งซื้อ ${formatQty(row.reorderPoint)}`}
            </p>
          )
        }} />
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !lines.complete || !neededBy}>บันทึกฉบับร่าง</button>
          <Link className="button" to={existing ? `/hq-requisitions/${existing.id}` : '/hq-requisitions'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
