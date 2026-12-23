import { Link, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { useMe } from '../../app/auth'
import { ConditionForm, ReceiveForm } from '../../components/MovementForms'
import { ShipForm } from '../../components/ShipForm'
import { Details, ItemCell, Table } from '../../components/Table'
import { ErrorNote, Flags, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht, formatDateTime, formatQty } from '../../lib/format'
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
  const inspect = useAction((body: { passed: boolean; note: string; version: number }) => unwrap(api.POST('/api/v1/transfers/{id}/inspection', { params, body })))
  const receive = useAction((body: Schemas['TransferReceiptInput'] & { version: number }) => unwrap(api.POST('/api/v1/transfers/{id}/receive', { params, body })))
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
      {allows('INSPECT') && <ConditionForm title="ตรวจสภาพของก่อนคืนคลัง HQ" isPending={inspect.isPending} error={inspect.error} onInspect={(passed, note) => inspect.mutate({ passed, note, version: t.version })} />}
      {allows('SHIP') && <ShipForm withFreight={t.kind !== 'SITE_TO_HQ'} isPending={ship.isPending} error={ship.error} onShip={(input) => ship.mutate({ ...input, version: t.version })} />}
      {allows('RECEIVE') && (
        <ReceiveForm lines={t.lines.map((l) => ({ ...l, id: l.itemId }))} substitute={t.substitute} isPending={receive.isPending} error={receive.error}
          shortNote="จำนวนที่ขาดจะค้างในคลังระหว่างทาง จนกว่าเจ้าหน้าที่คลังทำใบตัดสูญหายและได้รับอนุมัติ"
          onReceive={({ lines, ...input }) => receive.mutate({ ...input, version: t.version, lines: lines.map((l) => ({ itemId: l.id, qty: l.qty })) })} />
      )}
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
