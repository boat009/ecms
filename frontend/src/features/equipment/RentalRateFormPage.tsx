import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { decimalOnly, sum } from '../../lib/decimal'
import { formatPrice } from '../../lib/format'
import { useReusables } from '../../lib/useItems'
import { useSave } from '../../lib/useSave'
import { useRentalRate } from './equipmentData'

export function RentalRateFormPage() {
  const { id } = useParams()
  const existing = useRentalRate(id)
  if (existing.error) return <ErrorNote error={existing.error} />
  if (id && !existing.data) return <Loading />
  return <RentalRateForm existing={existing.data} />
}

function RentalRateForm({ existing }: { existing: Schemas['RentalRateDetail'] | undefined }) {
  const navigate = useNavigate()
  const [itemId, setItemId] = useState(existing?.itemId ?? '')
  const [depreciation, setDepreciation] = useState(existing?.depreciation ?? '')
  const [maintenance, setMaintenance] = useState(existing?.maintenance ?? '')
  const [effectiveFrom, setEffectiveFrom] = useState(existing?.effectiveFrom ?? '')
  const items = useReusables()
  const total = sum([depreciation, maintenance], 6)
  const { save, isPending, error, fields } = useSave(
    (body: Schemas['RentalRateInput'], key) =>
      existing
        ? unwrap(api.PUT('/api/v1/rental-rates/{id}', { params: { path: { id: existing.id } }, body: { ...body, version: existing.version } }))
        : unwrap(api.POST('/api/v1/rental-rates', { params: { header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`/equipment/rates/${saved.id}`),
  )
  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${existing.docNo}` : 'เสนออัตราค่าเช่า'} detail="อัตราใหม่ใช้กับค่าเช่าตั้งแต่วันที่มีผล ค่าเช่าที่ลงไปแล้วไม่เปลี่ยน" />
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save({ itemId, depreciation: depreciation || '0', maintenance: maintenance || '0', effectiveFrom }) }}>
        <ErrorNote error={items.error ?? error} />
        <div className="grid">
          <Field label="อุปกรณ์" error={fields.itemId}>
            <select value={itemId} disabled={!!existing} onChange={(e) => setItemId(e.target.value)} required>
              <option value="">เลือกอุปกรณ์</option>
              {items.options.map((i) => <option key={i.id} value={i.id}>{i.label}</option>)}
            </select>
          </Field>
          <Field label="ใช้ตั้งแต่วันที่" error={fields.effectiveFrom}><input type="date" value={effectiveFrom} onChange={(e) => setEffectiveFrom(e.target.value)} required /></Field>
          <Field label="ค่าเสื่อมต่อวัน (บาท)" error={fields.depreciation}><input inputMode="decimal" value={depreciation} onChange={(e) => setDepreciation(decimalOnly(e.target.value))} /></Field>
          <Field label="ค่าบำรุงรักษาต่อวัน (บาท)" error={fields.maintenance}><input inputMode="decimal" value={maintenance} onChange={(e) => setMaintenance(decimalOnly(e.target.value))} /></Field>
        </div>
        <p className="strong">ค่าเช่าต่อหน่วยต่อวัน {formatPrice(total)} บาท</p>
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !itemId || !effectiveFrom || !(Number(total) > 0)}>บันทึกฉบับร่าง</button>
          <Link className="button" to={existing ? `/equipment/rates/${existing.id}` : '/equipment/rates'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
