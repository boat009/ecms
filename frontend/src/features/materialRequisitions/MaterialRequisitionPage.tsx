import { Link, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { useMe } from '../../app/auth'
import { ShipForm } from '../../components/ShipForm'
import { Details, ItemCell, Table } from '../../components/Table'
import { ErrorNote, Flags, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht, formatDate, formatDateTime, formatQty } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { useMaterialRequisition } from './materialRequisitionData'

export function MaterialRequisitionPage() {
  const { id = '' } = useParams()
  const me = useMe()
  const { data: m, error } = useMaterialRequisition(id)
  const params = { path: { id } }
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/material-requisitions/{id}/submit', { params, body: { version } })))
  const cancel = useAction((version: number) => unwrap(api.POST('/api/v1/material-requisitions/{id}/cancel', { params, body: { version } })))
  const ship = useAction((body: Schemas['ShipInput'] & { version: number }) => unwrap(api.POST('/api/v1/material-requisitions/{id}/ship', { params, body })))
  if (error) return <ErrorNote error={error} />
  if (!m) return <Loading />
  const busy = submit.isPending || cancel.isPending
  return (
    <>
      <PageHeader title={m.docNo} detail={<><Status value={m.status} /> <Flags tags={m.route?.tags ?? []} /></>}
        actions={
          <>
            {m.actions.includes('EDIT') && <Link className="button" to="edit">แก้ไข</Link>}
            {m.actions.includes('CANCEL') && <button type="button" className="danger" disabled={busy} onClick={() => cancel.mutate(m.version)}>{m.status === 'APPROVED_RESERVED' ? 'ยกเลิกและปล่อยของที่จอง' : 'ยกเลิกใบเบิก'}</button>}
            {m.actions.includes('SUBMIT') && <button type="button" className="primary" disabled={busy} onClick={() => submit.mutate(m.version)}>ส่งอนุมัติ</button>}
            {m.transferId && <Link className="button" to={`/transfers/${m.transferId}`}>ดูใบโอนและการรับของ</Link>}
          </>
        } />
      <ErrorNote error={submit.error ?? cancel.error} withFields />
      {m.status === 'APPROVED_RESERVED' && m.expiresAt && <p className="note warn">ของถูกจองไว้ถึง {formatDateTime(m.expiresAt)} ถ้ายังไม่ส่ง ระบบจะปล่อยของและคืนงบ</p>}
      {m.actions.includes('SHIP') && <ShipForm withFreight isPending={ship.isPending} error={ship.error} onShip={(input) => ship.mutate({ ...input, version: m.version })} />}
      <div className="columns">
        <section className="card">
          <Details items={[
            ['โครงการ', `${m.projectCode} ${m.projectName}`], ['WBS', `${m.wbsCode} ${m.wbsName}`], ['วัตถุประสงค์', m.purpose], ['ต้องการใช้', formatDate(m.neededBy)],
            ['ผู้ขอ', m.createdBy], ['ยอดตามต้นทุนเฉลี่ย', m.total && `${formatBaht(m.total)} บาท`],
          ]} />
          <Table rows={m.lines} rowKey={(l) => l.itemId}
            columns={[
              { head: 'รายการ', cell: (l) => <ItemCell name={l.itemName} code={l.itemCode} /> },
              { head: 'ขอ', num: true, cell: (l) => `${formatQty(l.qty)} ${l.unit}` },
              ['DRAFT', 'RETURNED', 'PENDING_APPROVAL'].includes(m.status) && {
                head: 'คลัง HQ พร้อมจ่าย', num: true,
                cell: (l) => (l.availableQty === null ? 'ซ่อน' : <span className={Number(l.availableQty) < Number(l.qty) ? 'over' : ''}>{formatQty(l.availableQty)}</span>),
              },
            ]} />
        </section>
        {m.route && <ApprovalPanel key={m.route.id} route={m.route} />}
      </div>
      {!me.hidesCost && m.overBudget && <p className="note bad">ใบเบิกนี้เกินงบคงเหลือของ WBS จึงใช้เส้นทางอนุมัติกรณีเกินงบ</p>}
    </>
  )
}
