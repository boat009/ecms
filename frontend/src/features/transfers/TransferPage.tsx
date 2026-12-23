import { useState } from 'react'
import { Link, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { useMe } from '../../app/auth'
import { isQty } from '../../components/ItemLines'
import { ShipForm } from '../../components/ShipForm'
import { Details, ItemCell, Table } from '../../components/Table'
import { ErrorNote, Field, Flags, Loading, PageHeader, Status } from '../../components/ui'
import { decimalOnly } from '../../lib/decimal'
import { formatBaht, formatDateTime, formatQty, todayInBangkok } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { TRANSFER_KINDS, useTransfer } from './transferData'

export function TransferPage() {
  const { id = '' } = useParams()
  const me = useMe()
  const { data: t, error } = useTransfer(id)
  const params = { path: { id } }
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/transfers/{id}/submit', { params, body: { version } })))
  const cancel = useAction((version: number) => unwrap(api.POST('/api/v1/transfers/{id}/cancel', { params, body: { version } })))
  const ship = useAction((body: Schemas['ShipInput'] & { version: number }) => unwrap(api.POST('/api/v1/transfers/{id}/ship', { params, body })))
  if (error) return <ErrorNote error={error} />
  if (!t) return <Loading />
  const allows = (action: Schemas['TransferAction']) => t.actions.includes(action)
  const busy = submit.isPending || cancel.isPending
  const draft = t.status === 'DRAFT' || t.status === 'RETURNED'
  return (
    <>
      <PageHeader title={t.docNo} detail={<>{TRANSFER_KINDS[t.kind]} <Status value={t.status} /> <Flags tags={t.route?.tags ?? []} /></>}
        actions={
          <>
            {allows('EDIT') && <Link className="button" to="edit">แก้ไข</Link>}
            {allows('CANCEL') && <button type="button" className="danger" disabled={busy} onClick={() => cancel.mutate(t.version)}>ยกเลิกใบโอน</button>}
            {allows('SUBMIT') && <button type="button" className="primary" disabled={busy} onClick={() => submit.mutate(t.version)}>ส่งอนุมัติ</button>}
          </>
        } />
      <ErrorNote error={submit.error ?? cancel.error} withFields />
      {draft && t.kind === 'SITE_TO_HQ' && !allows('INSPECT') && t.inspection !== 'PASSED' && (
        <p className={`note ${t.inspection ? 'bad' : 'warn'}`}>{t.inspection ? 'QC ตรวจไม่ผ่าน ของชุดนี้คืนคลัง HQ ไม่ได้' : 'รอ QC ตรวจสภาพของก่อนส่งอนุมัติ'}</p>
      )}
      {allows('INSPECT') && <InspectForm transfer={t} />}
      {allows('SHIP') && <ShipForm withFreight={t.kind !== 'SITE_TO_HQ'} isPending={ship.isPending} error={ship.error} onShip={(input) => ship.mutate({ ...input, version: t.version })} />}
      {allows('RECEIVE') && <ReceiveForm transfer={t} />}
      {t.status === 'DISCREPANCY_ON_HOLD' && <p className="note bad">ของที่ขาดค้างอยู่ในคลังระหว่างทาง รอใบตัดสูญหายที่อนุมัติแล้ว</p>}
      <div className="columns">
        <section className="card">
          <Details items={[
            ['ต้นทาง', <>{t.fromName}{t.fromWbsCode && ` (${t.fromWbsCode})`}</>], ['ปลายทาง', <>{t.toName}{t.toWbsCode && ` (${t.toWbsCode})`}</>],
            ['ใบเบิก', t.mrId && <Link to={`/material-requisitions/${t.mrId}`}>{t.mrDocNo}</Link>], ['เหตุผล', t.reason], ['ผู้จัดทำ', t.createdBy],
            ['ผลตรวจ QC', t.inspection && `${t.inspection === 'PASSED' ? 'ผ่าน' : 'ไม่ผ่าน'} โดย ${t.inspectedBy ?? '-'}`],
            ['ส่งเมื่อ', t.shippedAt && formatDateTime(t.shippedAt)], ['รับเมื่อ', t.receivedAt && formatDateTime(t.receivedAt)],
            ['มูลค่า', t.value && `${formatBaht(t.value)} บาท`], ['ค่าขนส่ง', t.freight && `${formatBaht(t.freight)} บาท`],
          ]} />
          <Table rows={t.lines} rowKey={(l) => l.itemId}
            columns={[
              { head: 'รายการ', cell: (l) => <ItemCell name={l.itemName} code={l.itemCode} /> },
              { head: 'ส่ง', num: true, cell: (l) => `${formatQty(l.qty)} ${l.unit}` },
              t.receivedAt !== null && { head: 'รับจริง', num: true, cell: (l) => l.receivedQty && <span className={Number(l.receivedQty) < Number(l.qty) ? 'over' : ''}>{formatQty(l.receivedQty)}</span> },
              !me.hidesCost && { head: 'มูลค่า (บาท)', num: true, cell: (l) => (l.value ? formatBaht(l.value) : '-') },
              !me.hidesCost && t.kind !== 'SITE_TO_HQ' && { head: 'ค่าขนส่งที่ปัน', num: true, cell: (l) => (l.freightShare ? formatBaht(l.freightShare) : '-') },
            ]} />
        </section>
        {t.route && <ApprovalPanel key={t.route.id} route={t.route} />}
      </div>
    </>
  )
}

function InspectForm({ transfer: t }: { transfer: Schemas['Transfer'] }) {
  const [note, setNote] = useState('')
  const inspect = useAction((passed: boolean) => unwrap(api.POST('/api/v1/transfers/{id}/inspection', { params: { path: { id: t.id } }, body: { passed, note, version: t.version } })))
  return (
    <div className="card form">
      <h2>ตรวจสภาพของก่อนคืนคลัง HQ</h2>
      <ErrorNote error={inspect.error} withFields />
      <Field label="บันทึกผลตรวจ (จำเป็นเมื่อไม่ผ่าน)"><textarea rows={2} value={note} onChange={(e) => setNote(e.target.value)} /></Field>
      <div className="actions">
        <button type="button" className="primary" disabled={inspect.isPending} onClick={() => inspect.mutate(true)}>ผ่าน</button>
        <button type="button" className="danger" disabled={inspect.isPending || !note.trim()} onClick={() => inspect.mutate(false)}>ไม่ผ่าน</button>
      </div>
    </div>
  )
}

function ReceiveForm({ transfer: t }: { transfer: Schemas['Transfer'] }) {
  const [documentDate, setDocumentDate] = useState(todayInBangkok())
  const [substituteReason, setSubstituteReason] = useState('')
  const [qty, setQty] = useState<Record<string, string>>({})
  const receive = useAction((body: Schemas['TransferReceiptInput'] & { version: number }) => unwrap(api.POST('/api/v1/transfers/{id}/receive', { params: { path: { id: t.id } }, body })))
  const counted = (itemId: string) => qty[itemId] ?? ''
  const short = t.lines.some((l) => counted(l.itemId) !== '' && Number(counted(l.itemId)) < Number(l.qty))
  const ready = t.lines.every((l) => isQty(counted(l.itemId)) || Number(counted(l.itemId) || 'x') === 0) && (!t.substitute || substituteReason.trim())
  return (
    <form className="card form" noValidate onSubmit={(e) => {
      e.preventDefault()
      receive.mutate({ documentDate, substituteReason, version: t.version, lines: t.lines.map((l) => ({ itemId: l.itemId, qty: counted(l.itemId) })) })
    }}>
      <h2>ตรวจรับของที่ปลายทาง</h2>
      <ErrorNote error={receive.error} withFields />
      <div className="grid">
        <Field label="วันที่รับ"><input type="date" max={todayInBangkok()} value={documentDate} onChange={(e) => setDocumentDate(e.target.value)} required /></Field>
        {t.lines.map((l) => (
          <Field key={l.itemId} label={`${l.itemName} นับได้ (${l.unit}) จากที่ส่ง ${formatQty(l.qty)}`}>
            <input inputMode="decimal" value={counted(l.itemId)} onChange={(e) => setQty({ ...qty, [l.itemId]: decimalOnly(e.target.value) })} />
          </Field>
        ))}
        {t.substitute && <Field label="เหตุผลที่ทำแทนผู้รับของประจำ"><input value={substituteReason} onChange={(e) => setSubstituteReason(e.target.value)} required /></Field>}
      </div>
      {short && <p className="note warn">จำนวนที่ขาดจะค้างในคลังระหว่างทาง จนกว่าเจ้าหน้าที่คลังทำใบตัดสูญหายและได้รับอนุมัติ</p>}
      <div className="actions"><button type="submit" className="primary" disabled={receive.isPending || !ready}>บันทึกรับของ</button></div>
    </form>
  )
}
