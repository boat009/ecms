import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { ProjectWbsFields } from '../../components/ProjectWbs'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { decimalOnly } from '../../lib/decimal'
import { useSave } from '../../lib/useSave'
import { useBudgetTransfer } from './useBudgetTransfer'

export function BudgetTransferFormPage() {
  const { id } = useParams()
  const existing = useBudgetTransfer(id)
  if (existing.error) return <ErrorNote error={existing.error} />
  if (id && !existing.data) return <Loading />
  return <BudgetTransferForm existing={existing.data} />
}

function BudgetTransferForm({ existing }: { existing: Schemas['BudgetTransfer'] | undefined }) {
  const navigate = useNavigate()
  const [from, setFrom] = useState({ projectId: existing?.from.projectId ?? '', wbsId: existing?.from.wbsId ?? '' })
  const [to, setTo] = useState({ projectId: existing?.to.projectId ?? '', wbsId: existing?.to.wbsId ?? '' })
  const [amount, setAmount] = useState(existing?.amount ?? '')
  const [reason, setReason] = useState(existing?.reason ?? '')
  const { save, isPending, error, fields } = useSave(
    (body: Schemas['BudgetTransferInput'], key) =>
      existing
        ? unwrap(api.PUT('/api/v1/budget-transfers/{id}', { params: { path: { id: existing.id } }, body: { ...body, version: existing.version } }))
        : unwrap(api.POST('/api/v1/budget-transfers', { params: { header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`/budget-transfers/${saved.id}`),
  )
  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${existing.docNo}` : 'โอนงบ'} detail="โอนได้ไม่เกินงบคงเหลือของ WBS ต้นทาง งบเปลี่ยนเมื่ออนุมัติครบ" />
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save({ fromProjectId: from.projectId, fromWbsId: from.wbsId, toProjectId: to.projectId, toWbsId: to.wbsId, amount, reason }) }}>
        <ErrorNote error={error} />
        <div className="grid">
          <ProjectWbsFields prefix="จาก " value={from} fields={fields} names={{ projectId: 'fromProjectId', wbsId: 'fromWbsId' }} onChange={(value) => { setFrom(value); if (!to.projectId) setTo({ projectId: value.projectId, wbsId: '' }) }} />
        </div>
        <div className="grid">
          <ProjectWbsFields prefix="ไป " value={to} fields={fields} names={{ projectId: 'toProjectId', wbsId: 'toWbsId' }} onChange={setTo} />
        </div>
        <Field label="จำนวนเงิน (บาท)" error={fields.amount}><input inputMode="decimal" value={amount} onChange={(e) => setAmount(decimalOnly(e.target.value))} required /></Field>
        <Field label="เหตุผล" error={fields.reason}><textarea rows={2} value={reason} onChange={(e) => setReason(e.target.value)} required /></Field>
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !from.wbsId || !to.wbsId || !(Number(amount) > 0) || !reason.trim()}>บันทึกฉบับร่าง</button>
          <Link className="button" to={existing ? `/budget-transfers/${existing.id}` : '/budget-transfers'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
