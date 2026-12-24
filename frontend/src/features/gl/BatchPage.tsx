import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { useParams } from 'react-router'
import { api, ApiError, unwrap, type Schemas } from '../../api/client'
import { Details, Table } from '../../components/Table'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { decimalOnly } from '../../lib/decimal'
import { formatBaht, formatDate, formatDateTime } from '../../lib/format'
import { usePaged } from '../../lib/usePaged'
import { useAction } from '../../lib/useSave'
import { BatchStatus, ControlTotal } from './BatchStatus'

const SOURCES: Record<string, string> = {
  GR: 'รับของ', STO_SHIP: 'ส่งของออก', STO_RECEIVE: 'รับของโอน', ISSUE: 'เบิกใช้', WRITE_OFF: 'ตัดของสูญหาย', STOCK_WRITE_DOWN: 'ค่าเผื่อสินค้า', EQUIPMENT_LOSS: 'อุปกรณ์เสียหาย', EQUIPMENT_RENTAL: 'ค่าเช่าอุปกรณ์',
  TIMESHEET: 'ค่าแรง', SUBCON_IPC: 'งวดผู้รับเหมาช่วง', VO: 'งานแก้ไข', AP_INVOICE: 'ใบแจ้งหนี้', AP_PAYMENT: 'จ่ายเงิน', AR_BILLING: 'วางบิล', AR_RECEIPT: 'รับชำระ', PETTY_CASH: 'เงินสดย่อย', PETTY_CASH_FUND: 'ตั้งวงเงินสดย่อย', CLOSING: 'ปิดงวด',
}

export function BatchPage() {
  const { id = '' } = useParams()
  const params = { path: { id } }
  const { data: b, error } = useQuery({ queryKey: ['gl-batch', id], queryFn: () => unwrap(api.GET('/api/v1/gl/batches/{id}', { params })) })
  const [form, setForm] = useState(false)
  const [open, setOpen] = useState<string>()
  const send = useAction(() => unwrap(api.POST('/api/v1/gl/batches/{id}/send', { params })))
  const { visible, pager } = usePaged(b?.items ?? [])
  if (error) return <ErrorNote error={error} />
  if (!b) return <Loading />
  return (
    <>
      <PageHeader title={b.docNo} detail={<>{b.vouchers} ใบ <BatchStatus batch={b} /></>}
        actions={
          <>
            <a className="button" href={`/api/v1/gl/batches/${id}/file`} download>ดาวน์โหลด Excel</a>
            {b.actions.includes('CONFIRM') && !form && <button type="button" className={b.connected ? '' : 'primary'} onClick={() => setForm(true)}>ยืนยันว่านำเข้าเองแล้ว</button>}
            {b.actions.includes('SEND') && <button type="button" className="primary" disabled={send.isPending} onClick={() => send.mutate(undefined)}>ส่งเข้า ERP อีกครั้ง</button>}
          </>
        } />
      <ErrorNote error={send.error} />
      {b.error && <p className="note bad">ERP ตอบว่า: {b.error}</p>}
      {form && <ConfirmForm batch={b} onClose={() => setForm(false)} />}
      <section className="card">
        <Details items={[
          ['จัดชุดเมื่อ', formatDateTime(b.createdAt)], ['ผู้จัดชุด', b.triggeredBy], ['เดบิตใน ECMS (บาท)', formatBaht(b.debit)], ['เครดิตใน ECMS (บาท)', formatBaht(b.credit)],
          ['เดบิตใน ERP (บาท)', b.erpDebit && formatBaht(b.erpDebit)], ['เครดิตใน ERP (บาท)', b.erpCredit && formatBaht(b.erpCredit)], ['กระทบยอด', <ControlTotal batch={b} />],
          ['เข้า ERP เมื่อ', b.postedAt && formatDateTime(b.postedAt)], ['ผู้ยืนยันการนำเข้า', b.confirmedBy], ['ส่งแล้ว', b.tries > 0 && `${b.tries} ครั้ง`],
        ]} />
        <Table rows={visible} rowKey={(v) => v.id}
          columns={[
            { head: 'JV', cell: (v) => <>{v.docNo}<div className="muted">{v.reference}</div></> },
            { head: 'ที่มา', cell: (v) => <>{SOURCES[v.sourceType] ?? v.sourceType}<div className="muted">{v.projectCode}</div></> },
            { head: 'วันที่ลงบัญชี', cell: (v) => formatDate(v.postingDate) },
            { head: 'ยอด (บาท)', num: true, cell: (v) => formatBaht(v.amount) },
            { head: 'รายการบัญชี', cell: (v) => <><button type="button" aria-expanded={open === v.id} onClick={() => setOpen(open === v.id ? undefined : v.id)}>{open === v.id ? 'ซ่อน' : 'ดู'}</button>{open === v.id && <Lines id={v.id} />}</> },
          ]} />
        {pager}
      </section>
    </>
  )
}

function Lines({ id }: { id: string }) {
  const { data, error } = useQuery({ queryKey: ['gl-voucher', id], queryFn: () => unwrap(api.GET('/api/v1/gl/vouchers/{id}', { params: { path: { id } } })) })
  if (error) return <ErrorNote error={error} />
  if (!data) return <Loading />
  return (
    <ul className="jv-lines">
      {data.map((l, i) => <li key={i}>{Number(l.debit) > 0 ? 'เดบิต' : 'เครดิต'} {l.accountCode} {l.description}{l.wbsCode && ` (${l.wbsCode})`} <b>{formatBaht(Number(l.debit) > 0 ? l.debit : l.credit)}</b></li>)}
    </ul>
  )
}

function ConfirmForm({ batch: b, onClose }: { batch: Schemas['GLBatch']; onClose: () => void }) {
  const [body, setBody] = useState({ debit: '', credit: '' })
  const confirm = useAction(() => unwrap(api.POST('/api/v1/gl/batches/{id}/confirm', { params: { path: { id: b.id } }, body })))
  const fields = confirm.error instanceof ApiError ? confirm.error.fields : {}
  return (
    <form className="card" noValidate onSubmit={(e) => { e.preventDefault(); confirm.mutate(undefined, { onSuccess: onClose }) }}>
      <h2>ยืนยันว่านำเข้า ERP แล้ว</h2>
      <p>กรอกยอดรวมที่ ERP แสดงหลังนำเข้า ยอดต้องตรงกับ ECMS จึงจะปิดชุดได้</p>
      <ErrorNote error={confirm.error} />
      <div className="grid">
        <Field label="เดบิตรวมใน ERP (บาท)" error={fields.debit}><input inputMode="decimal" value={body.debit} onChange={(e) => setBody({ ...body, debit: decimalOnly(e.target.value) })} autoFocus /></Field>
        <Field label="เครดิตรวมใน ERP (บาท)" error={fields.credit}><input inputMode="decimal" value={body.credit} onChange={(e) => setBody({ ...body, credit: decimalOnly(e.target.value) })} /></Field>
      </div>
      <div className="actions">
        <button type="submit" className="primary" disabled={confirm.isPending || !body.debit || !body.credit}>ยืนยัน</button>
        <button type="button" onClick={onClose}>ยังไม่ยืนยัน</button>
      </div>
    </form>
  )
}
