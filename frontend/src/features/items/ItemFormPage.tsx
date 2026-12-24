import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { decimalOnly } from '../../lib/decimal'
import { useSave } from '../../lib/useSave'
import { ITEM_TYPES } from './itemTypes'
import { useItem } from './useItem'

export function ItemFormPage() {
  const { id } = useParams()
  const existing = useItem(id)
  if (existing.error) return <ErrorNote error={existing.error} />
  if (id && !existing.data) return <Loading />
  return <ItemForm key={id ?? 'new'} existing={existing.data} />
}

function initial(item: Schemas['ItemDetail'] | undefined): Schemas['ItemInput'] {
  if (!item) return { code: '', name: '', spec: '', unit: '', itemType: 'CONSUMABLE', referencePrice: null, qtyTolerancePct: '0', isActive: true, reason: '' }
  const latest = item.revisions[0]
  const inUse = item.status === 'ACTIVE' || item.status === 'INACTIVE'
  const from = latest && (!inUse || item.changeStatus) ? latest : { ...item, isActive: item.status === 'ACTIVE', reason: '' }
  const { name, spec, unit, itemType, referencePrice, qtyTolerancePct, isActive, reason } = from
  return { code: item.code, name, spec, unit, itemType, referencePrice, qtyTolerancePct, isActive, reason }
}

function ItemForm({ existing }: { existing: Schemas['ItemDetail'] | undefined }) {
  const navigate = useNavigate()
  const [body, setBody] = useState(() => initial(existing))
  const set = (change: Partial<typeof body>) => setBody({ ...body, ...change })
  const inUse = existing?.status === 'ACTIVE' || existing?.status === 'INACTIVE'
  const { save, isPending, error, fields } = useSave(
    (input: typeof body, key) =>
      existing
        ? unwrap(api.PUT('/api/v1/items/{id}', { params: { path: { id: existing.id } }, body: { ...input, version: existing.version } }))
        : unwrap(api.POST('/api/v1/items', { params: { header: { 'Idempotency-Key': key } }, body: input })),
    (saved) => void navigate(`/items/${saved.id}`),
  )
  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${existing.code}` : 'เพิ่มรหัสสินค้า'}
        detail={inUse ? 'ค่าเดิมใช้งานต่อจนกว่าการแก้ไขจะได้รับอนุมัติ' : 'ระบบตรวจรหัส ชื่อ สเปก และหน่วยซ้ำให้ก่อนบันทึก'} />
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save(body) }}>
        <ErrorNote error={error} />
        <div className="grid">
          <Field label="รหัสสินค้า" error={fields.code} hint="A-Z, 0-9 และขีดกลาง เปลี่ยนภายหลังไม่ได้">
            <input value={body.code} onChange={(e) => set({ code: e.target.value.toUpperCase() })} disabled={!!existing} />
          </Field>
          <Field label="ชื่อสินค้า" error={fields.name}><input value={body.name} onChange={(e) => set({ name: e.target.value })} /></Field>
          <Field label="สเปก" error={fields.spec}><input value={body.spec} onChange={(e) => set({ spec: e.target.value })} /></Field>
          <Field label="หน่วย" error={fields.unit} {...(inUse && { hint: 'เปลี่ยนไม่ได้หลังเริ่มใช้งาน' })}>
            <input value={body.unit} onChange={(e) => set({ unit: e.target.value })} disabled={inUse} />
          </Field>
          <Field label="ประเภท" error={fields.itemType}>
            <select value={body.itemType} onChange={(e) => set({ itemType: e.target.value as Schemas['ItemType'] })} disabled={inUse}>
              {Object.entries(ITEM_TYPES).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
            </select>
          </Field>
          <Field label="ราคาอ้างอิง (บาทต่อหน่วย)" error={fields.referencePrice} hint="ใช้เมื่อไม่มีราคาใน BOQ เว้นว่างได้">
            <input inputMode="decimal" value={body.referencePrice ?? ''} onChange={(e) => set({ referencePrice: decimalOnly(e.target.value) || null })} />
          </Field>
          <Field label="รับเกินจำนวนสั่งได้ (%)" error={fields.qtyTolerancePct}>
            <input inputMode="decimal" value={body.qtyTolerancePct} onChange={(e) => set({ qtyTolerancePct: decimalOnly(e.target.value) })} />
          </Field>
          {inUse && <Field label="เหตุผลที่แก้ไข" error={fields.reason}><input value={body.reason} onChange={(e) => set({ reason: e.target.value })} /></Field>}
        </div>
        {inUse && (
          <label className="check"><input type="checkbox" checked={body.isActive} onChange={(e) => set({ isActive: e.target.checked })} /> เปิดให้ใช้รหัสนี้ในเอกสารใหม่</label>
        )}
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !body.qtyTolerancePct}>บันทึกฉบับร่าง</button>
          <Link className="button" to={existing ? `/items/${existing.id}` : '/items'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
