import { useState } from 'react'
import { Link, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Empty, ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatDateTime } from '../../lib/format'
import { useAction, useSave } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { BankFields, draftBank } from './BankFields'
import { BANKS, useVendor, VENDOR_TYPES } from './vendorData'

export function VendorPage() {
  const { id = '' } = useParams()
  const me = useMe()
  const [changing, setChanging] = useState(false)
  const { data: vendor, error } = useVendor(id)
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/vendors/{id}/submit', { params: { path: { id } }, body: { version } })))
  if (error) return <ErrorNote error={error} />
  if (!vendor) return <Loading />

  return (
    <>
      <PageHeader title={`${vendor.code} ${vendor.name}`} detail={<Status value={vendor.status} />}
        actions={(vendor.canEdit || vendor.canSubmit) && (
          <>
            {vendor.canEdit && <Link className="button" to="edit">{vendor.status === 'REQUESTED' ? 'รับคำขอมาทำต่อ' : 'แก้ไข'}</Link>}
            {vendor.canChangeBank && !changing && <button type="button" onClick={() => setChanging(true)}>เปลี่ยนบัญชีธนาคาร</button>}
            {vendor.canSubmit && <button type="button" className="primary" disabled={submit.isPending} onClick={() => submit.mutate(vendor.version)}>ส่งอนุมัติ</button>}
          </>
        )} />
      <ErrorNote error={submit.error} withFields />
      {vendor.status === 'ON_HOLD_BANK' && <p className="note warn">พักการจ่ายเงินให้คู่ค้ารายนี้จนกว่าบัญชีใหม่จะได้รับอนุมัติ หากไม่อนุมัติ ระบบจะกลับไปใช้บัญชีเดิม</p>}
      {changing && <BankChangeForm vendor={vendor} onDone={() => setChanging(false)} />}
      <div className="columns">
        <div className="stack">
          <section className="card">
            <dl>
              <div><dt>เลขผู้เสียภาษี</dt><dd>{vendor.taxId}</dd></div>
              <div><dt>สาขา</dt><dd>{vendor.branchNo}</dd></div>
              <div><dt>ประเภท</dt><dd>{VENDOR_TYPES[vendor.vendorType]}</dd></div>
              <div><dt>เครดิต</dt><dd>{vendor.creditDays} วัน</dd></div>
              {vendor.requestedBy && <div><dt>ผู้ขอเปิด</dt><dd>{vendor.requestedBy}</dd></div>}
            </dl>
          </section>
          {can(me, 'vendor', 'READ') && <BankAccounts accounts={vendor.bankAccounts} />}
        </div>
        {vendor.route && <ApprovalPanel key={vendor.route.id} route={vendor.route} />}
      </div>
    </>
  )
}

const BankAccounts = ({ accounts }: { accounts: Schemas['BankAccount'][] }) => (
  <section className="card">
    <h2>บัญชีรับเงิน</h2>
    {accounts.length === 0 && <Empty>ยังไม่มีบัญชีธนาคาร</Empty>}
    {accounts.length > 0 && (
      <div className="table-wrap">
        <table>
          <thead><tr><th>ธนาคาร</th><th>ชื่อบัญชี</th><th>เลขที่บัญชี</th><th>บันทึกโดย</th><th>สถานะ</th></tr></thead>
          <tbody>
            {accounts.map((b) => (
              <tr key={b.changedAt + b.last4}>
                <td>{BANKS[b.bankCode] ?? b.bankCode}</td>
                <td>{b.accountName}</td>
                <td>{b.accountNo ?? `ลงท้าย ${b.last4}`}</td>
                <td>{b.changedBy}<div className="muted">{formatDateTime(b.changedAt)}</div></td>
                <td><Status value={b.status} /></td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    )}
  </section>
)

function BankChangeForm({ vendor, onDone }: { vendor: Schemas['Vendor']; onDone: () => void }) {
  const [bank, setBank] = useState(() => draftBank(vendor))
  const { save, isPending, error, fields } = useSave(
    (input: Schemas['BankInput']) =>
      unwrap(api.PUT('/api/v1/vendors/{id}/bank-account', { params: { path: { id: vendor.id } }, body: { bank: input, version: vendor.version } })),
    onDone,
  )
  return (
    <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save(bank) }}>
      <h2>เปลี่ยนบัญชีธนาคาร</h2>
      <p className="note warn">เมื่อส่งแล้ว ระบบจะพักการจ่ายเงินให้คู่ค้ารายนี้ทันที และส่งให้ผู้จัดการจัดซื้อกับ CFO อนุมัติ</p>
      <ErrorNote error={error} />
      <BankFields value={bank} onChange={setBank} fields={fields} />
      <div className="actions">
        <button type="submit" className="primary" disabled={isPending}>พักจ่ายเงินและส่งอนุมัติ</button>
        <button type="button" onClick={onDone}>ยกเลิก</button>
      </div>
    </form>
  )
}
