import { useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { WbsSelect } from '../../components/ProjectWbs'
import { Empty, ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { decimalOnly, subtract } from '../../lib/decimal'
import { formatBaht, todayInBangkok } from '../../lib/format'
import { useSave } from '../../lib/useSave'
import { CATEGORIES, useFunds, useVoucher } from './pettyCashData'

export function VoucherFormPage() {
  const { id } = useParams()
  const existing = useVoucher(id)
  const funds = useFunds()
  if (existing.error ?? funds.error) return <ErrorNote error={existing.error ?? funds.error} />
  if (!funds.data || (id && !existing.data)) return <Loading />
  return <VoucherForm existing={existing.data} funds={funds.data.filter((f) => f.isCustodian)} />
}

type Input = Schemas['PettyCashVoucherInput']

function VoucherForm({ existing, funds }: { existing: Schemas['PettyCashVoucher'] | undefined; funds: Schemas['PettyCashFund'][] }) {
  const navigate = useNavigate()
  const [query] = useSearchParams()
  const kind = existing?.kind ?? (query.get('kind') === 'REPLENISHMENT' ? 'REPLENISHMENT' : 'EXPENSE')
  const expense = kind === 'EXPENSE'
  const only = funds.length === 1 ? funds[0] : undefined
  const [form, setForm] = useState<Input>(() => ({
    kind, projectId: existing?.projectId ?? only?.projectId ?? '', wbsId: existing?.wbsId ?? null, payee: existing?.payee ?? '', category: existing?.category ?? '',
    amount: existing?.amount ?? (!expense && only ? subtract(only.limit, only.balance, 2) : ''), documentDate: existing?.documentDate ?? todayInBangkok(), note: existing?.note ?? '',
  }))
  const set = (change: Partial<Input>) => setForm({ ...form, ...change })
  const { save, isPending, error, fields } = useSave(
    (body: Input, key) =>
      existing
        ? unwrap(api.PUT('/api/v1/petty-cash/vouchers/{id}', { params: { path: { id: existing.id } }, body: { ...body, version: existing.version } }))
        : unwrap(api.POST('/api/v1/petty-cash/vouchers', { params: { header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`/petty-cash/${saved.id}`),
  )
  const fund = funds.find((f) => f.projectId === form.projectId)
  if (funds.length === 0) return <><PageHeader title="เงินสดย่อย" /><Empty>คุณยังไม่ได้เป็นผู้ถือเงินสดย่อยของโครงการใด ผู้จัดการบัญชีเป็นผู้ตั้งวงเงิน</Empty></>
  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${existing.docNo}` : expense ? 'บันทึกค่าใช้จ่ายเงินสดย่อย' : 'เบิกชดเชยวงเงิน'} detail={expense ? 'บันทึกแล้วแนบรูปใบเสร็จในหน้าถัดไปก่อนส่งอนุมัติ' : 'ขอเงินเติมกลับให้เต็มวงเงิน เท่ากับยอดที่อนุมัติจ่ายไปแล้ว'} />
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save(form) }}>
        <ErrorNote error={error} />
        {fields.kind && <p className="field-error">{fields.kind}</p>}
        <div className="grid">
          <Field label="โครงการ" error={fields.projectId}>
            <select value={form.projectId} disabled={!!existing || funds.length === 1} required onChange={(e) => {
              const next = funds.find((f) => f.projectId === e.target.value)
              set({ projectId: e.target.value, wbsId: null, ...(!expense && next && { amount: subtract(next.limit, next.balance, 2) }) })
            }}>
              <option value="">เลือกโครงการ</option>
              {funds.map((f) => <option key={f.id} value={f.projectId}>{f.projectCode} {f.projectName}</option>)}
            </select>
          </Field>
          {expense && <Field label="WBS" error={fields.wbsId}><WbsSelect projectId={form.projectId} value={form.wbsId ?? ''} onChange={(id) => set({ wbsId: id || null })} /></Field>}
          {expense && <Field label="ร้านค้าหรือผู้รับเงิน" error={fields.payee}><input value={form.payee} onChange={(e) => set({ payee: e.target.value })} required /></Field>}
          {expense && (
            <Field label="ประเภทค่าใช้จ่าย" error={fields.category}>
              <select value={form.category} onChange={(e) => set({ category: e.target.value })} required>
                <option value="">เลือกประเภท</option>
                {Object.entries(CATEGORIES).map(([code, label]) => <option key={code} value={code}>{label}</option>)}
              </select>
            </Field>
          )}
          <Field label="จำนวนเงิน (บาท)" error={fields.amount} {...(fund && { hint: expense ? `เงินสดในมือ ${formatBaht(fund.cash)} บาท` : `เบิกได้ไม่เกิน ${formatBaht(subtract(fund.limit, fund.balance, 2))} บาท` })}>
            <input inputMode="decimal" value={form.amount} onChange={(e) => set({ amount: decimalOnly(e.target.value) })} required />
          </Field>
          <Field label={expense ? 'วันที่ในใบเสร็จ' : 'วันที่เบิก'} error={fields.documentDate}><input type="date" max={todayInBangkok()} value={form.documentDate} onChange={(e) => set({ documentDate: e.target.value })} required /></Field>
        </div>
        <Field label="หมายเหตุ" error={fields.note}><input value={form.note} onChange={(e) => set({ note: e.target.value })} /></Field>
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !form.projectId || !(Number(form.amount) > 0) || (expense && (!form.wbsId || !form.payee.trim() || !form.category))}>{expense ? 'บันทึกและแนบใบเสร็จ' : 'บันทึกฉบับร่าง'}</button>
          <Link className="button" to={existing ? `/petty-cash/${existing.id}` : '/petty-cash'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
