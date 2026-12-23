import { Link, useParams } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Details, Table } from '../../components/Table'
import { ErrorNote, Flags, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht, formatDate, formatQty } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { useIpc } from './ipcData'

export function IpcPage() {
  const { id = '' } = useParams()
  const me = useMe()
  const { data: i, error } = useIpc(id)
  const params = { path: { id } }
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/ipcs/{id}/submit', { params, body: { version } })))
  const cancel = useAction((version: number) => unwrap(api.POST('/api/v1/ipcs/{id}/cancel', { params, body: { version } })))
  if (error) return <ErrorNote error={error} />
  if (!i) return <Loading />
  const busy = submit.isPending || cancel.isPending
  const sums: [label: string, value: string | null, sign: string][] = [
    ['มูลค่างานงวดนี้', i.gross, ''], ['หักคืนเงินล่วงหน้า', i.advance, '-'], ['หักเงินประกันผลงาน', i.retention, '-'], ['VAT', i.vat, ''], ['หัก ณ ที่จ่าย', i.wht, '-'], ['จ่ายสุทธิ', i.net, ''],
  ]
  return (
    <>
      <PageHeader title={i.docNo} detail={<>งวดที่ {i.periodNo} ของ {i.contractDocNo} <Status value={i.status} /> <Flags tags={i.route?.tags ?? []} /></>}
        actions={i.canEdit && (
          <>
            <Link className="button" to="edit">แก้ไข</Link>
            <button type="button" className="danger" disabled={busy} onClick={() => cancel.mutate(i.version)}>ยกเลิกใบเบิก</button>
            <button type="button" className="primary" disabled={busy} onClick={() => submit.mutate(i.version)}>ส่งอนุมัติ</button>
          </>
        )} />
      <ErrorNote error={submit.error ?? cancel.error} withFields />
      {i.canEdit && !i.inspectionId && <p className="note warn">ยังไม่ได้แนบผลตรวจ QC ส่งอนุมัติได้เมื่อ QC ตรวจผ่านแล้ว</p>}
      <div className="columns">
        <div className="stack">
          <section className="card">
            <Details items={[
              ['สัญญา', can(me, 'subcon_contract', 'READ') ? <Link to={`/subcontracts/${i.contractId}`}>{i.contractDocNo}</Link> : i.contractDocNo], ['ผู้รับเหมา', i.vendorName],
              ['โครงการ', `${i.projectCode} ${i.projectName}`], ['วันที่เอกสาร', formatDate(i.documentDate)],
              ['ผลตรวจ QC', i.inspectionId && (can(me, 'inspection', 'READ') ? <Link to={`/inspections/${i.inspectionId}`}>{i.inspectionDocNo}</Link> : i.inspectionDocNo)],
              ['ผู้จัดทำ', i.createdBy], ['ลงบัญชีวันที่', i.postingDate && formatDate(i.postingDate)], ['ครบกำหนดจ่าย', i.dueDate && formatDate(i.dueDate)], ['หมายเหตุ', i.note],
            ]} />
            <Table rows={i.lines} rowKey={(l) => l.contractLineId}
              columns={[
                { head: 'งาน', cell: (l) => <>{l.description}<div className="muted">{l.wbsCode}</div></> },
                { head: 'ผลงานสะสม', num: true, cell: (l) => `${formatQty(l.cumulativePct)}%` },
                !me.hidesCost && { head: 'งวดนี้ (บาท)', num: true, cell: (l) => l.amount && formatBaht(l.amount) },
              ]} />
          </section>
          {!me.hidesCost && (
            <section className="card">
              <h2>ยอดจ่าย</h2>
              <Table rows={sums} rowKey={([label]) => label}
                columns={[
                  { head: 'รายการ', cell: ([label]) => label },
                  { head: 'จำนวน (บาท)', num: true, cell: ([, value, sign]) => value && (Number(value) === 0 ? formatBaht(value) : `${sign}${formatBaht(value)}`) },
                ]} />
            </section>
          )}
        </div>
        {i.route && <ApprovalPanel key={i.route.id} route={i.route} />}
      </div>
    </>
  )
}
