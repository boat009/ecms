import { Link, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { hasRole, isSiteStaff, useMe } from '../../app/auth'
import { ConditionForm, ReceiveForm } from '../../components/MovementForms'
import { ShipForm } from '../../components/ShipForm'
import { Details, ItemCell, Table } from '../../components/Table'
import { ErrorNote, Flags, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht, formatDate, formatDateTime, formatQty } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { EQUIPMENT_KINDS, useEquipmentTransfer } from './equipmentData'

export function EquipmentTransferPage() {
  const { id = '' } = useParams()
  const me = useMe()
  const { data: t, error } = useEquipmentTransfer(id)
  const params = { path: { id } }
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/equipment-transfers/{id}/submit', { params, body: { version } })))
  const cancel = useAction((version: number) => unwrap(api.POST('/api/v1/equipment-transfers/{id}/cancel', { params, body: { version } })))
  const inspect = useAction((body: { passed: boolean; note: string; version: number }) => unwrap(api.POST('/api/v1/equipment-transfers/{id}/inspection', { params, body })))
  const ship = useAction((body: { documentDate: string; version: number }) => unwrap(api.POST('/api/v1/equipment-transfers/{id}/ship', { params, body })))
  const receive = useAction((body: Schemas['EquipmentReceiptInput'] & { version: number }) => unwrap(api.POST('/api/v1/equipment-transfers/{id}/receive', { params, body })))
  if (error) return <ErrorNote error={error} />
  if (!t) return <Loading />
  const allows = (action: Schemas['TransferAction']) => t.actions.includes(action)
  const busy = submit.isPending || cancel.isPending
  const back = t.kind === 'SITE_TO_HQ'
  const short = t.status === 'RECEIVED' && t.lines.some((l) => l.receivedQty !== null && Number(l.receivedQty) < Number(l.qty))
  const draft = t.status === 'DRAFT' || t.status === 'RETURNED'
  return (
    <>
      <PageHeader title={t.docNo} detail={<>{EQUIPMENT_KINDS[t.kind]} <Status value={t.status} /> <Flags tags={t.route?.tags ?? []} /></>}
        actions={
          <>
            {allows('EDIT') && <Link className="button" to="edit">แก้ไข</Link>}
            {allows('CANCEL') && <button type="button" className="danger" disabled={busy} onClick={() => cancel.mutate(t.version)}>ยกเลิกใบนี้</button>}
            {allows('SUBMIT') && <button type="button" className="primary" disabled={busy} onClick={() => submit.mutate(t.version)}>ส่งอนุมัติ</button>}
          </>
        } />
      <ErrorNote error={submit.error ?? cancel.error} withFields />
      {draft && back && !t.inspection && !allows('INSPECT') && <p className="note warn">รอ QC ประเมินสภาพอุปกรณ์ก่อนส่งคืน</p>}
      {draft && back && t.inspection === 'FAILED' && (
        <p className="note bad">QC พบของชำรุด: {t.inspectionNote} ต้องทำรายงานความเสียหายก่อนส่งคืน {(isSiteStaff(me) || hasRole(me, 'PM')) && t.lines[0]?.holdingId && <Link to={`/equipment/losses/new?holding=${t.lines[0].holdingId}`}>ทำรายงาน</Link>}</p>
      )}
      {short && back && <p className="note warn">คลัง HQ รับไม่ครบ ส่วนที่ขาดอยู่ใน<Link to="/equipment/losses">รายงานสูญหาย</Link>ที่ระบบร่างให้โครงการแล้ว</p>}
      {allows('INSPECT') && <ConditionForm title="ประเมินสภาพอุปกรณ์ก่อนส่งคืน" isPending={inspect.isPending} error={inspect.error} onInspect={(passed, note) => inspect.mutate({ passed, note, version: t.version })} />}
      {allows('SHIP') && <ShipForm withFreight={false} isPending={ship.isPending} error={ship.error} onShip={({ documentDate }) => ship.mutate({ documentDate, version: t.version })} />}
      {allows('RECEIVE') && (
        <ReceiveForm lines={t.lines} substitute={t.substitute} isPending={receive.isPending} error={receive.error}
          shortNote={back ? 'จำนวนที่ขาดจะสร้างรายงานสูญหายให้โครงการยื่นอนุมัติ' : 'จำนวนที่ขาดค้างในคลังระหว่างทาง และไม่คิดค่าเช่ากับโครงการ'}
          onReceive={({ lines, ...input }) => receive.mutate({ ...input, version: t.version, lines: lines.map((l) => ({ lineId: l.id, qty: l.qty })) })} />
      )}
      <div className="columns">
        <section className="card">
          <Details items={[
            ['โครงการ', `${t.projectCode} ${t.projectName}`], ['WBS ที่รับค่าเช่า', t.wbsCode], ['เหตุผล', t.reason], ['ผู้จัดทำ', t.createdBy], ['กำหนดคืน', t.plannedReturnOn && formatDate(t.plannedReturnOn)],
            ['ค่าเช่าประมาณการ', t.estimatedRent && `${formatBaht(t.estimatedRent)} บาท`],
            ['ผลประเมินสภาพ', t.inspection && `${t.inspection === 'PASSED' ? 'ผ่าน' : 'พบของชำรุด'} โดย ${t.inspectedBy ?? '-'}`],
            ['ส่งเมื่อ', t.shippedAt && formatDateTime(t.shippedAt)], ['รับเมื่อ', t.receivedAt && formatDateTime(t.receivedAt)],
          ]} />
          <Table rows={t.lines} rowKey={(l) => l.id}
            columns={[
              { head: 'อุปกรณ์', cell: (l) => <ItemCell name={l.itemName} code={l.itemCode} note={l.onSiteFrom && `อยู่ไซต์ตั้งแต่ ${formatDate(l.onSiteFrom)}`} /> },
              { head: 'จำนวน', num: true, cell: (l) => `${formatQty(l.qty)} ${l.unit}` },
              t.receivedAt !== null && { head: 'รับจริง', num: true, cell: (l) => l.receivedQty && <span className={Number(l.receivedQty) < Number(l.qty) ? 'over' : ''}>{formatQty(l.receivedQty)}</span> },
            ]} />
        </section>
        {t.route && <ApprovalPanel key={t.route.id} route={t.route} />}
      </div>
    </>
  )
}
