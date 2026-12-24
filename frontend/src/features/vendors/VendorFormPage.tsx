import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { digitsOnly } from '../../lib/decimal'
import { useSave } from '../../lib/useSave'
import { BankFields, draftBank } from './BankFields'
import { useVendor, VENDOR_TYPES } from './vendorData'

export function VendorFormPage() {
  const { id } = useParams()
  const existing = useVendor(id)
  if (existing.error) return <ErrorNote error={existing.error} />
  if (id && !existing.data) return <Loading />
  return <VendorForm key={id ?? 'new'} existing={existing.data} />
}

function VendorForm({ existing }: { existing: Schemas['Vendor'] | undefined }) {
  const navigate = useNavigate()
  const me = useMe()
  const inUse = existing?.status === 'ACTIVE' || existing?.status === 'ON_HOLD_BANK'
  // Senior Buyer ส่งคำขอได้แต่ห้ามกรอกบัญชีธนาคาร (SOD-03) ส่วนคู่ค้าที่ใช้งานแล้วแก้บัญชีด้วยขั้นตอนแยก
  const showBank = can(me, 'vendor', 'UPDATE') && !inUse
  const [body, setBody] = useState<Omit<Schemas['VendorInput'], 'bank'>>({
    name: existing?.name ?? '', taxId: existing?.taxId ?? '', branchNo: existing?.branchNo ?? '00000', vendorType: existing?.vendorType ?? 'SUPPLIER', creditDays: existing?.creditDays ?? 30,
  })
  const [bank, setBank] = useState(() => draftBank(existing))
  const set = (change: Partial<typeof body>) => setBody({ ...body, ...change })
  const { save, isPending, error, fields } = useSave(
    (input: Schemas['VendorInput'], key) =>
      existing
        ? unwrap(api.PUT('/api/v1/vendors/{id}', { params: { path: { id: existing.id } }, body: { ...input, version: existing.version } }))
        : unwrap(api.POST('/api/v1/vendors', { params: { header: { 'Idempotency-Key': key } }, body: input })),
    (saved) => void navigate(`/vendors/${saved.id}`),
  )
  const onSubmit = () => save(showBank && Object.values(bank).some(Boolean) ? { ...body, bank } : body)

  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${existing.code}` : can(me, 'vendor', 'UPDATE') ? 'เพิ่มคู่ค้า' : 'ขอเปิดคู่ค้า'}
        detail={showBank ? 'ผู้จัดการจัดซื้อและ CFO เป็นผู้อนุมัติ' : inUse ? 'แก้บัญชีธนาคารได้จากหน้ารายละเอียด' : 'ธุรการจัดซื้อจะกรอกบัญชีธนาคารและส่งอนุมัติต่อ'} />
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); onSubmit() }}>
        <ErrorNote error={error} />
        <div className="grid">
          <Field label="ชื่อนิติบุคคลหรือบุคคล" error={fields.name}><input value={body.name} onChange={(e) => set({ name: e.target.value })} /></Field>
          <Field label="เลขผู้เสียภาษี 13 หลัก" error={fields.taxId}>
            <input inputMode="numeric" maxLength={17} value={body.taxId} onChange={(e) => set({ taxId: digitsOnly(e.target.value) })} disabled={inUse} />
          </Field>
          <Field label="สาขา" error={fields.branchNo} hint="สำนักงานใหญ่ใช้ 00000">
            <input inputMode="numeric" maxLength={5} value={body.branchNo} onChange={(e) => set({ branchNo: digitsOnly(e.target.value) })} disabled={inUse} />
          </Field>
          <Field label="ประเภท" error={fields.vendorType}>
            <select value={body.vendorType} onChange={(e) => set({ vendorType: e.target.value as Schemas['VendorType'] })}>
              {Object.entries(VENDOR_TYPES).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
            </select>
          </Field>
          <Field label="เครดิต (วัน)" error={fields.creditDays}>
            <input inputMode="numeric" maxLength={3} value={body.creditDays} onChange={(e) => set({ creditDays: Number(digitsOnly(e.target.value)) })} />
          </Field>
        </div>
        {showBank && <fieldset className="wide-set"><legend>บัญชีรับเงิน</legend><BankFields value={bank} onChange={setBank} fields={fields} /></fieldset>}
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending}>{showBank ? 'บันทึกฉบับร่าง' : inUse ? 'บันทึก' : 'ส่งคำขอ'}</button>
          <Link className="button" to={existing ? `/vendors/${existing.id}` : '/vendors'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
