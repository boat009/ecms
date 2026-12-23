import { useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { ItemLines, useItemLines, type ItemOption } from '../../components/ItemLines'
import { ProjectField, ProjectWbsFields } from '../../components/ProjectWbs'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { formatDate, formatQty } from '../../lib/format'
import { useReusables } from '../../lib/useItems'
import { useSave } from '../../lib/useSave'
import { useEquipmentTransfer, useHoldings } from './equipmentData'

export function EquipmentTransferFormPage() {
  const { id } = useParams()
  const existing = useEquipmentTransfer(id)
  if (existing.error) return <ErrorNote error={existing.error} />
  if (id && !existing.data) return <Loading />
  return <EquipmentTransferForm existing={existing.data} />
}

function EquipmentTransferForm({ existing }: { existing: Schemas['EquipmentTransfer'] | undefined }) {
  const navigate = useNavigate()
  const [query] = useSearchParams()
  const [kind, setKind] = useState<Schemas['EquipmentTransferInput']['kind']>(existing?.kind ?? (query.get('kind') === 'SITE_TO_HQ' ? 'SITE_TO_HQ' : 'HQ_TO_SITE'))
  const [place, setPlace] = useState({ projectId: existing?.projectId ?? '', wbsId: existing?.wbsId ?? '' })
  const [plannedReturnOn, setPlannedReturnOn] = useState(existing?.plannedReturnOn ?? '')
  const [reason, setReason] = useState(existing?.reason ?? '')
  const borrow = kind === 'HQ_TO_SITE'
  // ใบยืมเลือกจากรหัสสินค้า ใบคืนเลือกจากรายการที่ไซต์ถืออยู่ ฟอร์มใช้ช่องเลือกเดียวกัน
  const lines = useItemLines(existing?.lines.map((l) => ({ itemId: l.holdingId ?? l.itemId, qty: l.qty })))
  const items = useReusables()
  const holdings = useHoldings()
  const held = holdings.data?.filter((h) => h.projectId === place.projectId && h.status === 'ON_SITE') ?? []
  const options = borrow ? items.options : held.map((h): ItemOption => ({ id: h.id, unit: h.unit, label: `${h.itemCode} ${h.itemName} ที่ ${h.wbsCode} ตั้งแต่ ${formatDate(h.onSiteFrom)}` }))
  const { save, isPending, error, fields } = useSave(
    (body: Schemas['EquipmentTransferInput'], key) =>
      existing
        ? unwrap(api.PUT('/api/v1/equipment-transfers/{id}', { params: { path: { id: existing.id } }, body: { ...body, version: existing.version } }))
        : unwrap(api.POST('/api/v1/equipment-transfers', { params: { header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`/equipment/transfers/${saved.id}`),
  )
  const lineFields = Object.fromEntries(Object.entries(fields).map(([field, message]) => [field.replace('.holdingId', '.itemId'), message]))
  const clearLines = () => lines.setLines(lines.lines.slice(0, 1).map((l) => ({ ...l, itemId: '', qty: '' })))
  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${existing.docNo}` : borrow ? 'ขอยืมอุปกรณ์' : 'ส่งคืนอุปกรณ์'}
        detail={borrow ? 'ระบบประมาณค่าเช่าถึงวันกำหนดคืนเพื่อเทียบกับงบของ WBS' : 'QC ต้องประเมินสภาพก่อนส่งคืน ค่าเช่าหยุดเมื่อคลัง HQ รับของ'} />
      <form className="card form" noValidate onSubmit={(e) => {
        e.preventDefault()
        save({
          kind, projectId: place.projectId, reason, ...(borrow && { wbsId: place.wbsId, plannedReturnOn }),
          lines: lines.value.map(({ itemId, qty }) => (borrow ? { itemId, qty } : { holdingId: itemId, qty })),
        })
      }}>
        <ErrorNote error={items.error ?? holdings.error ?? error} />
        {fields.lines && <p className="field-error">{fields.lines}</p>}
        <div className="grid">
          <Field label="ประเภท" error={fields.kind}>
            <select value={kind} disabled={!!existing} onChange={(e) => { setKind(e.target.value as typeof kind); clearLines() }}>
              <option value="HQ_TO_SITE">ยืมจากคลัง HQ</option>
              <option value="SITE_TO_HQ">ส่งคืนคลัง HQ</option>
            </select>
          </Field>
          {borrow
            ? <ProjectWbsFields value={place} onChange={setPlace} fields={fields} />
            : <ProjectField value={place.projectId} disabled={!!existing} error={fields.projectId} onChange={(projectId) => { setPlace({ projectId, wbsId: '' }); clearLines() }} />}
          {borrow && <Field label="กำหนดคืน" error={fields.plannedReturnOn}><input type="date" value={plannedReturnOn} onChange={(e) => setPlannedReturnOn(e.target.value)} required /></Field>}
          <Field label="เหตุผล" error={fields.reason}><input value={reason} onChange={(e) => setReason(e.target.value)} required /></Field>
        </div>
        {!borrow && place.projectId && holdings.data && held.length === 0 && <p className="note warn">โครงการนี้ไม่มีอุปกรณ์ที่ส่งคืนได้</p>}
        <ItemLines state={lines} options={options} fields={lineFields} noun="อุปกรณ์" note={(id, qty) => {
          const h = borrow ? undefined : held.find((x) => x.id === id)
          if (!h) return null
          const short = qty !== '' && Number(qty) < Number(h.qty)
          return (
            <p className={`line-note ${Number(qty) > Number(h.qty) ? 'field-error' : 'muted'}`}>
              ทะเบียนมี {formatQty(h.qty)} {h.unit}{short && ' ส่วนที่ไม่คืนยังคิดค่าเช่าต่อ ถ้าหายให้ทำรายงานสูญหาย'}
            </p>
          )
        }} />
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !lines.complete || !place.projectId || !reason.trim() || (borrow && (!place.wbsId || !plannedReturnOn))}>บันทึกฉบับร่าง</button>
          <Link className="button" to={existing ? `/equipment/transfers/${existing.id}` : '/equipment/transfers'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
