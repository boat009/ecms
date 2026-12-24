import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useParams } from 'react-router'
import { api, ApiError, unwrap, type Schemas } from '../../api/client'
import { Details, Table } from '../../components/Table'
import { ErrorNote, Field, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht, formatDate, formatDateTime, todayInBangkok } from '../../lib/format'
import { useAction } from '../../lib/useSave'

export function BankExportPage() {
  const { id = '' } = useParams()
  const { data: x, error } = useQuery({ queryKey: ['bank-export', id], queryFn: () => unwrap(api.GET('/api/v1/bank-exports/{id}', { params: { path: { id } } })) })
  const [confirming, setConfirming] = useState(false)
  if (error) return <ErrorNote error={error} />
  if (!x) return <Loading />
  return (
    <>
      <PageHeader title={x.docNo} detail={`${x.payments} ใบ รวม ${formatBaht(x.total)} บาท`}
        actions={
          <>
            {x.canDownload && <a className="button" href={`/api/v1/bank-exports/${id}/file`} download>ดาวน์โหลดไฟล์</a>}
            {x.canConfirm && !confirming && <button type="button" className="primary" onClick={() => setConfirming(true)}>บันทึกว่าโอนแล้ว</button>}
          </>
        } />
      {confirming && x.canConfirm && <ConfirmForm key={x.paid} item={x} onClose={() => setConfirming(false)} />}
      <section className="card">
        <Details items={[
          ['ไฟล์', x.fileName], ['ผู้ส่งออก', x.exportedBy], ['ส่งออกเมื่อ', formatDateTime(x.exportedAt)],
        ]} />
        <div><div className="muted">SHA-256 ใช้เทียบก่อนอัปโหลดเข้าธนาคารว่าไฟล์ไม่ถูกแก้</div><code className="hash">{x.sha256}</code></div>
        <Table rows={x.lines} rowKey={(l) => l.id}
          columns={[
            { head: 'ใบสั่งจ่าย', cell: (l) => <Link to={`/payments/${l.id}`}>{l.docNo}</Link> },
            { head: 'คู่ค้า', cell: (l) => l.vendorName },
            { head: 'บัญชีปลายทาง', cell: (l) => `${l.bankCode} ลงท้าย ${l.accountLast4}` },
            { head: 'ยอดโอน (บาท)', num: true, cell: (l) => formatBaht(l.amount) },
            { head: 'สถานะ', cell: (l) => <><Status value={l.status} />{l.paidOn && <div className="muted">{formatDate(l.paidOn)} {l.bankReference}</div>}</> },
          ]} />
      </section>
    </>
  )
}

function ConfirmForm({ item: x, onClose }: { item: Schemas['BankExport']; onClose: () => void }) {
  const open = x.lines.filter((l) => l.status === 'EXPORTED_LOCKED')
  const [picked, setPicked] = useState(open.map((l) => l.id))
  const [paidOn, setPaidOn] = useState(todayInBangkok())
  const [reference, setReference] = useState('')
  const confirm = useAction(() => unwrap(api.POST('/api/v1/bank-exports/{id}/confirm-paid', { params: { path: { id: x.id } }, body: { paymentIds: picked, paidOn, reference } })))
  const fields = confirm.error instanceof ApiError ? confirm.error.fields : {}
  return (
    <form className="card" noValidate onSubmit={(e) => { e.preventDefault(); confirm.mutate(undefined, { onSuccess: onClose }) }}>
      <h2>บันทึกว่าธนาคารโอนแล้ว</h2>
      <p>เลือกเฉพาะรายการที่ธนาคารยืนยันว่าโอนสำเร็จ บันทึกแล้วแก้กลับไม่ได้</p>
      <ErrorNote error={confirm.error} />
      <fieldset>
        {open.map((l) => (
          <label key={l.id} className="check"><input type="checkbox" checked={picked.includes(l.id)} onChange={(e) => setPicked(e.target.checked ? [...picked, l.id] : picked.filter((p) => p !== l.id))} />{l.docNo} {l.vendorName} {formatBaht(l.amount)} บาท</label>
        ))}
      </fieldset>
      <div className="grid">
        <Field label="วันที่ธนาคารโอน" error={fields.paidOn}><input type="date" max={todayInBangkok()} value={paidOn} onChange={(e) => setPaidOn(e.target.value)} /></Field>
        <Field label="เลขอ้างอิงของธนาคาร" error={fields.reference}><input value={reference} onChange={(e) => setReference(e.target.value)} /></Field>
      </div>
      <div className="actions">
        <button type="submit" className="primary" disabled={confirm.isPending || picked.length === 0}>ยืนยัน {picked.length} ใบ</button>
        <button type="button" onClick={onClose}>ยังไม่บันทึก</button>
      </div>
    </form>
  )
}
