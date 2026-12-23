import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { decimalOnly } from '../../lib/decimal'
import { todayInBangkok } from '../../lib/format'
import { useSave } from '../../lib/useSave'
import { useHQBudget } from './hqBudgetData'

export function HQBudgetFormPage() {
  const { id } = useParams()
  const existing = useHQBudget(id)
  if (existing.error) return <ErrorNote error={existing.error} />
  if (id && !existing.data) return <Loading />
  return <HQBudgetForm existing={existing.data} />
}

function HQBudgetForm({ existing }: { existing: Schemas['HQBudgetDetail'] | undefined }) {
  const navigate = useNavigate()
  const thisYear = Number(todayInBangkok().slice(0, 4))
  const [year, setYear] = useState(existing?.year ?? thisYear + 1)
  const [amount, setAmount] = useState(existing?.amount ?? '')
  const { save, isPending, error, fields } = useSave(
    (body: Schemas['HQBudgetInput'], key) =>
      existing
        ? unwrap(api.PUT('/api/v1/hq-budgets/{id}', { params: { path: { id: existing.id } }, body: { ...body, version: existing.version } }))
        : unwrap(api.POST('/api/v1/hq-budgets', { params: { header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`/hq-budgets/${saved.id}`),
  )
  return (
    <>
      <PageHeader title={existing ? 'แก้ไขงบคลังกลาง' : 'เสนองบคลังกลาง'} detail="ส่งอนุมัติต่อ CFO แล้ว MD ตาม TOA #30" />
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save({ year, amount }) }}>
        <ErrorNote error={error} />
        <div className="grid">
          <Field label="ปี พ.ศ." error={fields.year}>
            <select value={year} disabled={!!existing} onChange={(e) => setYear(Number(e.target.value))}>
              {[...new Set([thisYear, thisYear + 1, thisYear + 2, year])].map((y) => <option key={y} value={y}>{y + 543}</option>)}
            </select>
          </Field>
          <Field label="วงเงิน (บาท)" error={fields.amount}>
            <input inputMode="decimal" value={amount} onChange={(e) => setAmount(decimalOnly(e.target.value))} required />
          </Field>
        </div>
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !amount}>บันทึกฉบับร่าง</button>
          <Link className="button" to={existing ? `/hq-budgets/${existing.id}` : '/hq-budgets'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
