import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { ReasonForm } from '../../components/ReasonForm'
import { Details, Table } from '../../components/Table'
import { ErrorNote, Flags, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht, formatDate, formatDateTime, formatQty } from '../../lib/format'
import { useAction, useSave } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { ReleaseForm } from './ReleaseForm'
import { contractNo, useSubcontract } from './subcontractData'

type Closing = 'VOID' | 'SHORT_CLOSE'
type Contract = Schemas['Subcontract']

const CLOSING = {
  VOID: { title: 'ยกเลิกสัญญา (Void)', detail: 'คืนงบที่ผูกพันไว้ทั้งสัญญา ใช้ได้เมื่อยังไม่เคยเบิกงวด', confirm: 'ยกเลิกสัญญา' },
  SHORT_CLOSE: { title: 'ปิดยอดงานที่เหลือ (Short-Close)', detail: 'คืนงบเฉพาะงานที่ยังไม่ได้เบิก หลังจากนี้เบิกงวดเพิ่มไม่ได้ แต่ยังคืนเงินประกันได้', confirm: 'ปิดยอดงานที่เหลือ' },
}

export function SubcontractPage() {
  const { id = '' } = useParams()
  const navigate = useNavigate()
  const { data: c, error } = useSubcontract(id)
  const [open, setOpen] = useState<Closing | 'RELEASE'>()
  const params = { path: { id } }
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/subcontracts/{id}/submit', { params, body: { version } })))
  const cancel = useAction((version: number) => unwrap(api.POST('/api/v1/subcontracts/{id}/cancel', { params, body: { version } })))
  const close = useAction(({ kind, ...body }: { kind: Closing; reason: string; version: number }) =>
    kind === 'VOID' ? unwrap(api.POST('/api/v1/subcontracts/{id}/void', { params, body })) : unwrap(api.POST('/api/v1/subcontracts/{id}/short-close', { params, body })))
  const release = useSave(
    (body: Schemas['RetentionReleaseInput'], key) => unwrap(api.POST('/api/v1/subcontracts/{id}/retention-releases', { params: { ...params, header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`/retention-releases/${saved.id}`),
  )
  if (error) return <ErrorNote error={error} />
  if (!c) return <Loading />
  const allows = (action: Contract['actions'][number]) => c.actions.includes(action)
  const busy = submit.isPending || cancel.isPending
  return (
    <>
      <PageHeader title={contractNo(c)} detail={<>{c.scope} <Status value={c.status} /> <Flags tags={c.route?.tags ?? []} /></>}
        actions={
          <>
            {allows('EDIT') && <Link className="button" to="edit">แก้ไข</Link>}
            {allows('AMEND') && <Link className="button" to="amend">แก้ไขสัญญาที่อนุมัติแล้ว</Link>}
            {allows('CANCEL') && <button type="button" className="danger" disabled={busy} onClick={() => cancel.mutate(c.version)}>ยกเลิกฉบับร่าง</button>}
            {allows('WITHDRAW_AMENDMENT') && <button type="button" disabled={busy} onClick={() => cancel.mutate(c.version)}>กลับไปใช้ฉบับเดิม</button>}
            {allows('VOID') && <button type="button" className="danger" onClick={() => setOpen('VOID')}>ยกเลิก (Void)</button>}
            {allows('SHORT_CLOSE') && <button type="button" className="danger" onClick={() => setOpen('SHORT_CLOSE')}>ปิดยอดงานที่เหลือ</button>}
            {allows('RELEASE_RETENTION') && <button type="button" onClick={() => setOpen('RELEASE')}>คืนเงินประกัน</button>}
            {allows('CREATE_IPC') && <Link className="button primary" to={`/ipcs/new?contract=${c.id}`}>เบิกงวดงาน</Link>}
            {allows('SUBMIT') && <button type="button" className="primary" disabled={busy} onClick={() => submit.mutate(c.version)}>ส่งอนุมัติ</button>}
          </>
        } />
      <ErrorNote error={submit.error ?? cancel.error} withFields />
      {(open === 'VOID' || open === 'SHORT_CLOSE') && allows(open) && (
        <ReasonForm {...CLOSING[open]} isPending={close.isPending} error={close.error} onClose={() => setOpen(undefined)}
          onConfirm={(reason) => close.mutate({ kind: open, reason, version: c.version }, { onSuccess: () => setOpen(undefined) })} />
      )}
      {open === 'RELEASE' && allows('RELEASE_RETENTION') && <ReleaseForm available={c.retentionReleasable} form={release} onClose={() => setOpen(undefined)} />}
      {c.budget.map((b) => (
        <p key={b.wbsCode} className={`note ${Number(b.required) > Number(b.remaining) ? 'bad' : ''}`}>
          งบคงเหลือของ {b.wbsCode} {b.wbsName} {formatBaht(b.remaining)} บาท สัญญานี้ใช้เพิ่ม {formatBaht(b.required)} บาท
        </p>
      ))}
      <div className="columns">
        <div className="stack">
          <section className="card">
            <Details items={[
              ['ผู้รับเหมา', c.vendorName], ['โครงการ', `${c.projectCode} ${c.projectName}`], ['ผู้จัดทำ', c.createdBy],
              ['สิ้นสุดระยะรับประกัน', c.warrantyUntil && formatDate(c.warrantyUntil)],
              ['หักคืนเงินล่วงหน้า', `${formatQty(c.advancePct)}%`], ['หักเงินประกันผลงาน', `${formatQty(c.retentionPct)}%`],
              ['VAT', `${formatQty(c.vatPct)}%`], ['หัก ณ ที่จ่าย', `${formatQty(c.whtPct)}%`],
              ['เงินล่วงหน้าที่ยังหักไม่ครบ', Number(c.advanceLeft) > 0 && `${formatBaht(c.advanceLeft)} บาท`],
              ['เงินประกันที่ถือไว้', `${formatBaht(c.retentionHeld)} บาท`], ['เหตุผลที่ปิด', c.closeReason],
            ]} />
            <Table rows={c.lines} rowKey={(l) => l.id}
              columns={[
                { head: 'งาน', cell: (l) => <>{l.description}<div className="muted">{l.wbsCode} {l.wbsName}</div></> },
                { head: 'มูลค่า (บาท)', num: true, cell: (l) => formatBaht(l.amount) },
                { head: 'เบิกแล้ว (บาท)', num: true, cell: (l) => formatBaht(l.certified) },
              ]}
              foot={<tr><th>รวม ไม่รวม VAT</th><td className="num">{formatBaht(c.total)}</td><td className="num">{formatBaht(c.certified)}</td></tr>} />
          </section>
          <Certificates contract={c} />
          {c.revisions.length > 0 && (
            <section className="card">
              <h2>ประวัติแก้ไข</h2>
              <Table rows={c.revisions} rowKey={(r) => r.revision}
                columns={[
                  { head: 'ฉบับก่อนแก้', cell: (r) => (r.revision === 0 ? 'ฉบับแรก' : `แก้ไขครั้งที่ ${r.revision}`) },
                  { head: 'เหตุผล', cell: (r) => <>{r.reason}<div className="muted">{r.createdBy} · {formatDateTime(r.createdAt)}</div></> },
                  { head: 'มูลค่าเดิม (บาท)', num: true, cell: (r) => formatBaht(r.total) },
                ]} />
            </section>
          )}
        </div>
        {c.route && <ApprovalPanel key={c.route.id} route={c.route} />}
      </div>
    </>
  )
}

function Certificates({ contract: c }: { contract: Contract }) {
  const me = useMe()
  // ผู้ที่เห็นสัญญาบางคนไม่มีสิทธิ์เปิดใบเบิกงวดหรือใบคืนเงินประกัน จึงแสดงเลขที่โดยไม่มีลิงก์
  const link = (resource: string, to: string, text: string) => (can(me, resource, 'READ') ? <Link to={to}>{text}</Link> : text)
  return (
    <>
      {c.certificates.length > 0 && (
        <section className="card">
          <h2>งวดงาน (IPC)</h2>
          <Table rows={c.certificates} rowKey={(i) => i.id}
            columns={[
              { head: 'งวดที่', cell: (i) => i.periodNo },
              { head: 'เลขที่', cell: (i) => link('subcon_ipc', `/ipcs/${i.id}`, i.docNo) },
              { head: 'วันที่', cell: (i) => formatDate(i.documentDate) },
              { head: 'มูลค่างาน (บาท)', num: true, cell: (i) => i.gross && formatBaht(i.gross) },
              { head: 'จ่ายสุทธิ (บาท)', num: true, cell: (i) => i.net && formatBaht(i.net) },
              { head: 'สถานะ', cell: (i) => <Status value={i.status} /> },
            ]} />
        </section>
      )}
      {c.releases.length > 0 && (
        <section className="card">
          <h2>การคืนเงินประกัน</h2>
          <Table rows={c.releases} rowKey={(r) => r.id}
            columns={[
              { head: 'เลขที่', cell: (r) => link('retention', `/retention-releases/${r.id}`, r.docNo) },
              { head: 'ผู้จัดทำ', cell: (r) => r.createdBy },
              { head: 'จำนวน (บาท)', num: true, cell: (r) => formatBaht(r.amount) },
              { head: 'สถานะ', cell: (r) => <Status value={r.status} /> },
            ]} />
        </section>
      )}
    </>
  )
}
