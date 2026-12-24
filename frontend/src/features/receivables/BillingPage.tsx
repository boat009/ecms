import { useState } from 'react'
import { Link, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { ReasonForm } from '../../components/ReasonForm'
import { Details, Table } from '../../components/Table'
import { ErrorNote, Field, Loading, PageHeader, Status } from '../../components/ui'
import { decimalOnly } from '../../lib/decimal'
import { formatBaht, formatDate, formatQty, todayInBangkok } from '../../lib/format'
import { useAction, useSave } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { BILLING_KINDS, useBilling } from './billingData'
import { ETaxCard } from './ETaxCard'

export function BillingPage() {
  const { id = '' } = useParams()
  const { data: b, error } = useBilling(id)
  const [receiving, setReceiving] = useState(false)
  const [voiding, setVoiding] = useState<string>()
  const params = { path: { id } }
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/ar-billings/{id}/submit', { params, body: { version } })))
  const cancel = useAction((version: number) => unwrap(api.POST('/api/v1/ar-billings/{id}/cancel', { params, body: { version } })))
  const revoke = useAction(({ receiptId, ...body }: { receiptId: string; reason: string; version: number }) => unwrap(api.POST('/api/v1/ar-billings/{id}/receipts/{receiptId}/void', { params: { path: { id, receiptId } }, body })))
  if (error) return <ErrorNote error={error} />
  if (!b) return <Loading />
  const busy = submit.isPending || cancel.isPending
  return (
    <>
      <PageHeader title={b.docNo} detail={<>{BILLING_KINDS[b.kind]} {b.clientName} <Status value={b.status} /></>}
        actions={
          <>
            {b.canEdit && <Link className="button" to="edit">แก้ไข</Link>}
            {b.canEdit && <button type="button" className="danger" disabled={busy} onClick={() => cancel.mutate(b.version)}>ยกเลิกใบวางบิล</button>}
            {b.canEdit && <button type="button" className="primary" disabled={busy} onClick={() => submit.mutate(b.version)}>ส่งอนุมัติ</button>}
            {b.canReceive && Number(b.outstanding) > 0 && !receiving && <button type="button" className="primary" onClick={() => setReceiving(true)}>บันทึกรับชำระ</button>}
          </>
        } />
      <ErrorNote error={submit.error ?? cancel.error} withFields />
      {receiving && b.canReceive && <ReceiveForm billing={b} onClose={() => setReceiving(false)} />}
      {voiding && <ReasonForm title="ยกเลิกรายการรับชำระ" detail="ยอดค้างรับจะเพิ่มกลับ ระบบแจ้งผู้จัดการบัญชีและเก็บรายการเดิมไว้ตรวจสอบ" confirm="ยืนยันยกเลิกรายการ" isPending={revoke.isPending} error={revoke.error}
        onConfirm={(reason) => revoke.mutate({ receiptId: voiding, reason, version: b.version }, { onSuccess: () => setVoiding(undefined) })} onClose={() => setVoiding(undefined)} />}
      <div className="columns">
        <div className="stack">
          <section className="card">
            <Details items={[
              ['โครงการ', `${b.projectCode} ${b.projectName}`], ['สัญญา', <Link to={`/contracts/${b.contractId}`}>{b.contractNo}</Link>], ['งวดตามสัญญา', b.milestoneName], ['รายละเอียด', b.description],
              ['ใบรับรองผลงานจากลูกค้า', b.clientReference], ['วันที่วางบิล', formatDate(b.documentDate)], ['ครบกำหนดชำระ', formatDate(b.dueDate)], ['วันที่ลงบัญชี', b.postingDate && formatDate(b.postingDate)], ['ผู้จัดทำ', b.createdBy],
            ]} />
            <Table rows={[['มูลค่างาน', b.gross], ['หักเงินล่วงหน้า', `-${b.advanceDeduct}`], ['หักเงินประกันผลงาน', `-${b.retentionDeduct}`], [`VAT ${formatQty(b.vatRate)}%`, b.vat]].filter(([, v], i) => i === 0 || Number(v) !== 0)} rowKey={([label]) => label ?? ''}
              columns={[{ head: 'รายการ', cell: ([label]) => label }, { head: 'บาท', num: true, cell: ([, value]) => formatBaht(value ?? '0') }]}
              foot={<tr><th>ยอดเรียกเก็บ</th><td className="num">{formatBaht(b.receivable)}</td></tr>} />
          </section>
          {(b.receipts.length > 0 || b.canReceive) && (
            <section className="card">
              <h2>การรับชำระ</h2>
              <Details items={[['รับแล้ว (บาท)', formatBaht(b.received)], ['ค้างรับ (บาท)', <b>{formatBaht(b.outstanding)}</b>]]} />
              {b.receipts.length > 0 && (
                <Table rows={b.receipts} rowKey={(r) => r.id}
                  columns={[
                    { head: 'วันที่รับ', cell: (r) => <>{formatDate(r.receivedOn)}<div className="muted">{r.reference}</div></> },
                    { head: 'เงินเข้า (บาท)', num: true, cell: (r) => formatBaht(r.amount) },
                    { head: 'หัก ณ ที่จ่าย (บาท)', num: true, cell: (r) => formatBaht(r.wht) },
                    { head: 'ผู้บันทึก', cell: (r) => r.createdBy },
                    { head: '', cell: (r) => (r.voidReason ? <><span className="tag bad">ยกเลิกแล้ว</span><div className="muted">{r.voidReason} โดย {r.voidedBy}</div></> : b.canReceive && <button type="button" onClick={() => setVoiding(r.id)}>ยกเลิกรายการ</button>) },
                  ]} />
              )}
            </section>
          )}
          <ETaxCard key={b.version} billing={b} />
        </div>
        {b.route && <ApprovalPanel key={b.route.id} route={b.route} />}
      </div>
    </>
  )
}

function ReceiveForm({ billing: b, onClose }: { billing: Schemas['ARBilling']; onClose: () => void }) {
  const [form, setForm] = useState<Schemas['ARReceiptInput']>({ receivedOn: todayInBangkok(), amount: b.outstanding, wht: '', reference: '' })
  const set = (change: Partial<Schemas['ARReceiptInput']>) => setForm({ ...form, ...change })
  const { save, isPending, error, fields } = useSave(
    (body: Schemas['ARReceiptInput'], key) => unwrap(api.POST('/api/v1/ar-billings/{id}/receipts', { params: { path: { id: b.id }, header: { 'Idempotency-Key': key } }, body })),
    onClose,
  )
  return (
    <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save({ ...form, wht: form.wht || '0' }) }}>
      <h2>บันทึกรับชำระ</h2>
      <p>ค้างรับ {formatBaht(b.outstanding)} บาท เงินเข้ารวมภาษีหัก ณ ที่จ่ายต้องไม่เกินยอดนี้</p>
      <ErrorNote error={error} />
      <div className="grid">
        <Field label="วันที่เงินเข้า" error={fields.receivedOn}><input type="date" max={todayInBangkok()} value={form.receivedOn} onChange={(e) => set({ receivedOn: e.target.value })} required /></Field>
        <Field label="เงินเข้าบัญชี (บาท)" error={fields.amount}><input inputMode="decimal" value={form.amount} onChange={(e) => set({ amount: decimalOnly(e.target.value) })} required /></Field>
        <Field label="ภาษีที่ลูกค้าหัก ณ ที่จ่าย (บาท)" error={fields.wht}><input inputMode="decimal" value={form.wht} onChange={(e) => set({ wht: decimalOnly(e.target.value) })} /></Field>
        <Field label="เลขอ้างอิงการโอนหรือเช็ค" error={fields.reference}><input value={form.reference} onChange={(e) => set({ reference: e.target.value })} /></Field>
      </div>
      <div className="actions">
        <button type="submit" className="primary" disabled={isPending || !(Number(form.amount) > 0)}>บันทึก</button>
        <button type="button" onClick={onClose}>ยังไม่บันทึก</button>
      </div>
    </form>
  )
}
