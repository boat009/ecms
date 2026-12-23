import { useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { isQty } from '../../components/ItemLines'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { decimalOnly } from '../../lib/decimal'
import { formatQty, todayInBangkok } from '../../lib/format'
import { useSave } from '../../lib/useSave'
import { useHoldings, useLoss } from './equipmentData'

export function LossFormPage() {
  const { id } = useParams()
  const existing = useLoss(id)
  if (existing.error) return <ErrorNote error={existing.error} />
  if (id && !existing.data) return <Loading />
  return <LossForm existing={existing.data} />
}

function LossForm({ existing }: { existing: Schemas['EquipmentLossDetail'] | undefined }) {
  const navigate = useNavigate()
  const [query] = useSearchParams()
  const [holdingId, setHoldingId] = useState(existing?.holdingId ?? query.get('holding') ?? '')
  const [kind, setKind] = useState<Schemas['EquipmentLossInput']['kind']>(existing?.kind ?? (query.has('holding') ? 'DAMAGED' : 'LOST'))
  const [qty, setQty] = useState(existing?.qty ?? '')
  const [amount, setAmount] = useState(existing?.kind === 'DAMAGED' ? (existing.amount ?? '') : '')
  const [foundOn, setFoundOn] = useState(existing?.foundOn ?? todayInBangkok())
  const [reason, setReason] = useState(existing?.reason ?? '')
  const holdings = useHoldings()
  const options = holdings.data?.filter((h) => h.status === 'ON_SITE' || h.id === holdingId) ?? []
  const holding = options.find((h) => h.id === holdingId)
  const damaged = kind === 'DAMAGED'
  const { save, isPending, error, fields } = useSave(
    (body: Schemas['EquipmentLossInput'], key) =>
      existing
        ? unwrap(api.PUT('/api/v1/equipment-losses/{id}', { params: { path: { id: existing.id } }, body: { ...body, version: existing.version } }))
        : unwrap(api.POST('/api/v1/equipment-losses', { params: { header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`/equipment/losses/${saved.id}`),
  )
  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${existing.docNo}` : 'รายงานอุปกรณ์สูญหายหรือชำรุด'} detail={damaged ? 'ของชำรุดยังอยู่ในทะเบียนและส่งคืนได้ โครงการรับค่าซ่อม' : 'ของที่หายออกจากทะเบียนเมื่ออนุมัติ โครงการรับมูลค่าตามบัญชี'} />
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save({ holdingId, kind, qty, amount: damaged ? amount : '0', foundOn, reason }) }}>
        <ErrorNote error={holdings.error ?? error} />
        <div className="grid">
          <Field label="อุปกรณ์" error={fields.holdingId}>
            <select value={holdingId} disabled={!!existing} onChange={(e) => setHoldingId(e.target.value)} required>
              <option value="">เลือกจากทะเบียน</option>
              {options.map((h) => <option key={h.id} value={h.id}>{h.projectCode} {h.itemCode} {h.itemName} ({h.wbsCode})</option>)}
            </select>
          </Field>
          <Field label="ประเภท" error={fields.kind}><select value={kind} onChange={(e) => setKind(e.target.value as typeof kind)}><option value="LOST">สูญหาย</option><option value="DAMAGED">ชำรุด</option></select></Field>
          <Field label={holding ? `จำนวน (${holding.unit})` : 'จำนวน'} error={fields.qty} {...(holding && { hint: `ทะเบียนมี ${formatQty(holding.qty)}` })}><input inputMode="decimal" value={qty} onChange={(e) => setQty(decimalOnly(e.target.value))} required /></Field>
          {damaged && <Field label="ค่าซ่อม (บาท)" error={fields.amount}><input inputMode="decimal" value={amount} onChange={(e) => setAmount(decimalOnly(e.target.value))} required /></Field>}
          <Field label="วันที่พบ" error={fields.foundOn}><input type="date" max={todayInBangkok()} value={foundOn} onChange={(e) => setFoundOn(e.target.value)} required /></Field>
        </div>
        <Field label="เหตุการณ์" error={fields.reason}><textarea rows={3} value={reason} onChange={(e) => setReason(e.target.value)} required /></Field>
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !holdingId || !isQty(qty) || !reason.trim() || (damaged && !(Number(amount) > 0))}>บันทึกฉบับร่าง</button>
          <Link className="button" to={existing ? `/equipment/losses/${existing.id}` : '/equipment/losses'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
