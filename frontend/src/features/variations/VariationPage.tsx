import { useState } from 'react'
import { Link, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { useMe } from '../../app/auth'
import { Details, Table } from '../../components/Table'
import { ErrorNote, Field, Flags, Loading, PageHeader, Status } from '../../components/ui'
import { decimalOnly } from '../../lib/decimal'
import { formatBaht, formatDate, todayInBangkok } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { useVariation, VARIATION_KINDS } from './variationData'

type Variation = Schemas['Variation']

const deliveryEffect = (days: number) => (days === 0 ? 'ไม่กระทบ' : days > 0 ? `ขยาย ${days} วัน` : `เร็วขึ้น ${-days} วัน`)

export function VariationPage() {
  const { id = '' } = useParams()
  const me = useMe()
  const { data: v, error } = useVariation(id)
  const [form, setForm] = useState<'DECISION' | 'CLAIM'>()
  const params = { path: { id } }
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/variation-orders/{id}/submit', { params, body: { version } })))
  const cancel = useAction((version: number) => unwrap(api.POST('/api/v1/variation-orders/{id}/cancel', { params, body: { version } })))
  if (error) return <ErrorNote error={error} />
  if (!v) return <Loading />
  const allows = (action: Variation['actions'][number]) => v.actions.includes(action)
  const busy = submit.isPending || cancel.isPending
  const rework = v.kind === 'REWORK'
  const close = () => setForm(undefined)
  return (
    <>
      <PageHeader title={v.docNo} detail={<>{VARIATION_KINDS[v.kind]} <Status value={v.status} /> <Flags tags={v.route?.tags ?? []} /></>}
        actions={
          <>
            {allows('EDIT') && <Link className="button" to="edit">แก้ไข</Link>}
            {allows('CANCEL') && <button type="button" className="danger" disabled={busy} onClick={() => cancel.mutate(v.version)}>ยกเลิก VO</button>}
            {allows('CLAIM') && <button type="button" onClick={() => setForm('CLAIM')}>เสนอประมาณการรายได้</button>}
            {allows('CLIENT_DECISION') && <button type="button" className="primary" onClick={() => setForm('DECISION')}>บันทึกผลจากลูกค้า</button>}
            {allows('SUBMIT') && <button type="button" className="primary" disabled={busy} onClick={() => submit.mutate(v.version)}>ส่งอนุมัติ</button>}
          </>
        } />
      <ErrorNote error={submit.error ?? cancel.error} withFields />
      {form === 'DECISION' && allows('CLIENT_DECISION') && <DecisionForm variation={v} onClose={close} />}
      {form === 'CLAIM' && allows('CLAIM') && <ClaimForm variation={v} onClose={close} />}
      <div className="columns">
        <div className="stack">
          <section className="card">
            <Details items={[
              ['โครงการ', `${v.projectCode} ${v.projectName}`], ['เหตุผล', v.reason], ['ผู้จัดทำ', v.createdBy], ['ผลต่อวันส่งมอบ', !rework && deliveryEffect(v.deliveryDays)],
              ['ประมาณการรายได้', v.estimate && `${formatBaht(v.estimate)} บาท${v.estimateApproved ? '' : ' (รออนุมัติ)'}`], ['เหตุผลของประมาณการ', v.claimBasis],
              ['ลูกค้าตอบเมื่อ', v.clientDecidedOn && formatDate(v.clientDecidedOn)], ['เอกสารอ้างอิงของลูกค้า', v.clientReference], ['บันทึกจากลูกค้า', v.clientNote],
            ]} />
            <Table rows={v.lines.map((l, i) => ({ ...l, i }))} rowKey={(l) => l.i}
              columns={[
                { head: 'งาน', cell: (l) => <>{l.description}<div className="muted">{l.wbsCode} {l.wbsName}</div></> },
                !me.hidesCost && !rework && { head: 'ราคาขาย (บาท)', num: true, cell: (l) => l.selling && formatBaht(l.selling) },
                !me.hidesCost && { head: 'ต้นทุน (บาท)', num: true, cell: (l) => l.control && formatBaht(l.control) },
              ]}
              foot={!me.hidesCost && <tr><th>รวม</th>{!rework && <td className="num">{v.selling && formatBaht(v.selling)}</td>}<td className="num">{v.control && formatBaht(v.control)}</td></tr>} />
          </section>
          {v.budget.length > 0 && (
            <section className="card">
              <h2>ผลต่องบเมื่อลูกค้าอนุมัติ</h2>
              <Table rows={v.budget} rowKey={(b) => b.wbsCode}
                columns={[
                  { head: 'WBS', cell: (b) => `${b.wbsCode} ${b.wbsName}` },
                  { head: 'งบเดิม (บาท)', num: true, cell: (b) => formatBaht(b.control) },
                  { head: 'ใช้และผูกพันแล้ว (บาท)', num: true, cell: (b) => formatBaht(b.spent) },
                  { head: 'งบใหม่ (บาท)', num: true, cell: (b) => <span className={Number(b.after) < Number(b.spent) ? 'over' : ''}>{formatBaht(b.after)}</span> },
                ]} />
            </section>
          )}
        </div>
        <div className="stack">
          {v.claimRoute && <ApprovalPanel key={v.claimRoute.id} route={v.claimRoute} />}
          {v.route && <ApprovalPanel key={v.route.id} route={v.route} />}
        </div>
      </div>
    </>
  )
}

function DecisionForm({ variation: v, onClose }: { variation: Variation; onClose: () => void }) {
  const [decidedOn, setDecidedOn] = useState(todayInBangkok())
  const [reference, setReference] = useState('')
  const [note, setNote] = useState('')
  const decide = useAction((approved: boolean) => unwrap(api.POST('/api/v1/variation-orders/{id}/client-decision', { params: { path: { id: v.id } }, body: { approved, decidedOn, reference, note, version: v.version } })))
  const button = (approved: boolean, label: string, tone: string) => (
    <button type="button" className={tone} disabled={decide.isPending || !reference.trim()} onClick={() => decide.mutate(approved, { onSuccess: onClose })}>{label}</button>
  )
  return (
    <div className="card form">
      <h2>บันทึกผลจากลูกค้า</h2>
      <p>บันทึกแล้วแก้ไขไม่ได้ ถ้าลูกค้าอนุมัติ ระบบปรับงบ มูลค่าสัญญา และวันส่งมอบทันที</p>
      <ErrorNote error={decide.error} withFields />
      <div className="grid">
        <Field label="วันที่ลูกค้าตอบ"><input type="date" max={todayInBangkok()} value={decidedOn} onChange={(e) => setDecidedOn(e.target.value)} required /></Field>
        <Field label="เลขที่เอกสารของลูกค้า"><input value={reference} onChange={(e) => setReference(e.target.value)} required /></Field>
        <Field label="บันทึกเพิ่มเติม"><input value={note} onChange={(e) => setNote(e.target.value)} /></Field>
      </div>
      <div className="actions">
        {button(true, 'ลูกค้าอนุมัติ', 'primary')}
        {button(false, 'ลูกค้าไม่อนุมัติ', 'danger')}
        <button type="button" onClick={onClose}>ยังไม่บันทึก</button>
      </div>
    </div>
  )
}

function ClaimForm({ variation: v, onClose }: { variation: Variation; onClose: () => void }) {
  const [estimate, setEstimate] = useState('')
  const [basis, setBasis] = useState('')
  const claim = useAction(() => unwrap(api.POST('/api/v1/variation-orders/{id}/claim', { params: { path: { id: v.id } }, body: { estimate, basis, version: v.version } })))
  return (
    <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); claim.mutate(undefined, { onSuccess: onClose }) }}>
      <h2>เสนอประมาณการรายได้จาก VO ที่ลูกค้ายังไม่อนุมัติ</h2>
      <p>บันทึกแล้วส่งอนุมัติตาม TOA #21 ทันที</p>
      <ErrorNote error={claim.error} withFields />
      <Field label="ประมาณการรายได้ (บาท)" {...(v.selling && { hint: `ราคาขายที่เสนอลูกค้า ${formatBaht(v.selling)} บาท` })}><input inputMode="decimal" value={estimate} onChange={(e) => setEstimate(decimalOnly(e.target.value))} required /></Field>
      <Field label="เหตุผลที่เชื่อว่าจะได้รับ"><textarea rows={2} value={basis} onChange={(e) => setBasis(e.target.value)} required /></Field>
      <div className="actions">
        <button type="submit" className="primary" disabled={claim.isPending || !(Number(estimate) > 0) || !basis.trim()}>ส่งอนุมัติประมาณการ</button>
        <button type="button" onClick={onClose}>ยกเลิก</button>
      </div>
    </form>
  )
}
