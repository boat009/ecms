import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { api, unwrap, type Schemas } from '../../api/client'
import { hasRole, useMe } from '../../app/auth'
import { Details, Table } from '../../components/Table'
import { Empty, ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { decimalOnly, subtract } from '../../lib/decimal'
import { formatBaht, formatDate } from '../../lib/format'
import { useSave } from '../../lib/useSave'
import { useFunds } from './pettyCashData'

type Fund = Schemas['PettyCashFund']

export function FundsPage() {
  const me = useMe()
  const funds = useFunds()
  const [counting, setCounting] = useState('')
  const [editing, setEditing] = useState<Fund | 'NEW'>()
  const manager = hasRole(me, 'ACCOUNTING_MANAGER')
  const counter = manager || hasRole(me, 'SENIOR_ACCOUNTANT')
  const close = () => setEditing(undefined)
  return (
    <>
      <PageHeader title="วงเงินเงินสดย่อยและการตรวจนับ" detail="ฝ่ายบัญชีสุ่มตรวจนับเงินสดทุกโครงการอย่างน้อยเดือนละครั้ง ผู้ถือเงินตรวจนับของตนเองไม่ได้"
        actions={manager && !editing && <button type="button" className="primary" onClick={() => setEditing('NEW')}>ตั้งวงเงินโครงการ</button>} />
      <ErrorNote error={funds.error} />
      {funds.isPending && <Loading />}
      {editing && funds.data && <FundForm key={editing === 'NEW' ? 'new' : editing.id} fund={editing === 'NEW' ? undefined : editing} funds={funds.data} onClose={close} />}
      {funds.data?.length === 0 && <Empty>ยังไม่มีโครงการที่ตั้งวงเงินสดย่อย</Empty>}
      {funds.data?.map((f) => (
        <section className="card" key={f.id}>
          <div className="page-header">
            <h2>{f.projectCode} {f.projectName}</h2>
            <div className="actions">
              {manager && <button type="button" onClick={() => setEditing(f)}>แก้วงเงินหรือผู้ถือเงิน</button>}
              {counter && !f.isCustodian && counting !== f.id && <button type="button" onClick={() => setCounting(f.id)}>บันทึกการตรวจนับ</button>}
            </div>
          </div>
          <Details items={[
            ['ผู้ถือเงิน', f.custodian], ['วงเงิน (บาท)', formatBaht(f.limit)], ['เงินสดที่ควรมีในมือ (บาท)', <b>{formatBaht(f.cash)}</b>], ['รออนุมัติ (บาท)', formatBaht(f.pending)],
            ['ตรวจนับเดือนนี้', f.countedThisMonth ? <span className="tag ok">ตรวจแล้ว</span> : <span className="tag warn">ยังไม่ได้ตรวจ</span>],
          ]} />
          {counting === f.id && <CountForm fund={f} onClose={() => setCounting('')} />}
          {f.counts.length > 0 && (
            <Table rows={f.counts} rowKey={(c) => c.id}
              columns={[
                { head: 'วันที่ตรวจนับ', cell: (c) => <>{formatDate(c.countedOn)}<div className="muted">{c.countedBy}</div></> },
                { head: 'ตามระบบ (บาท)', num: true, cell: (c) => formatBaht(c.expected) },
                { head: 'นับได้ (บาท)', num: true, cell: (c) => formatBaht(c.counted) },
                { head: 'ต่าง (บาท)', num: true, cell: (c) => { const d = subtract(c.counted, c.expected, 2); return <span className={Number(d) === 0 ? '' : 'over'}>{formatBaht(d)}</span> } },
                { head: 'หมายเหตุ', cell: (c) => c.note },
              ]} />
          )}
        </section>
      ))}
    </>
  )
}

function CountForm({ fund, onClose }: { fund: Fund; onClose: () => void }) {
  const [counted, setCounted] = useState('')
  const [note, setNote] = useState('')
  const { save, isPending, error, fields } = useSave(
    (body: { counted: string; note: string }, key) => unwrap(api.POST('/api/v1/petty-cash/funds/{id}/counts', { params: { path: { id: fund.id }, header: { 'Idempotency-Key': key } }, body })),
    onClose,
  )
  const differs = counted !== '' && Number(subtract(counted, fund.cash, 2)) !== 0
  return (
    <form className="form stack" noValidate onSubmit={(e) => { e.preventDefault(); save({ counted, note }) }}>
      <ErrorNote error={error} />
      <div className="grid">
        <Field label="เงินสดที่นับได้ (บาท)" error={fields.counted}><input inputMode="decimal" value={counted} onChange={(e) => setCounted(decimalOnly(e.target.value))} autoFocus required /></Field>
        <Field label={differs ? 'คำชี้แจงส่วนต่าง' : 'หมายเหตุ'} error={fields.note} {...(differs && { hint: `ต่างจากระบบ ${formatBaht(subtract(counted, fund.cash, 2))} บาท ต้องระบุเหตุผล` })}><input value={note} onChange={(e) => setNote(e.target.value)} /></Field>
      </div>
      <div className="actions">
        <button type="submit" className="primary" disabled={isPending || !counted || (differs && !note.trim())}>บันทึกผลตรวจนับ</button>
        <button type="button" onClick={onClose}>ยกเลิก</button>
      </div>
    </form>
  )
}

function FundForm({ fund, funds, onClose }: { fund: Fund | undefined; funds: Fund[]; onClose: () => void }) {
  const custodians = useQuery({ queryKey: ['petty-cash-custodians'], queryFn: () => unwrap(api.GET('/api/v1/petty-cash/custodians')) })
  const [projectId, setProjectId] = useState(fund?.projectId ?? '')
  const [custodianId, setCustodianId] = useState(fund?.custodianId ?? '')
  const [limit, setLimit] = useState(fund?.limit ?? '')
  const { save, isPending, error, fields } = useSave(
    (body: Schemas['PettyCashFundInput']) => unwrap(api.PUT('/api/v1/projects/{id}/petty-cash-fund', { params: { path: { id: projectId } }, body })),
    onClose,
  )
  const options = custodians.data ?? []
  const projects = [...new Map(options.filter((c) => !funds.some((f) => f.projectId === c.projectId)).map((c) => [c.projectId, c])).values()]
  return (
    <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save({ custodianId, limit, version: fund?.version ?? 0 }) }}>
      <h2>{fund ? `วงเงินของ ${fund.projectCode} ${fund.projectName}` : 'ตั้งวงเงินโครงการ'}</h2>
      <ErrorNote error={custodians.error ?? error} />
      {!fund && custodians.data && projects.length === 0 && <p className="note">ไม่มีโครงการที่ตั้งวงเงินเพิ่มได้ PM ต้องเพิ่มธุรการหน้างานในทีมโครงการก่อน</p>}
      <div className="grid">
        {!fund && (
          <Field label="โครงการ">
            <select value={projectId} onChange={(e) => { setProjectId(e.target.value); setCustodianId('') }} required>
              <option value="">เลือกโครงการ</option>
              {projects.map((p) => <option key={p.projectId} value={p.projectId}>{p.projectCode} {p.projectName}</option>)}
            </select>
          </Field>
        )}
        <Field label="ผู้ถือเงิน (ธุรการหน้างาน)" error={fields.custodianId}>
          <select value={custodianId} disabled={!projectId} onChange={(e) => setCustodianId(e.target.value)} required>
            <option value="">เลือกผู้ถือเงิน</option>
            {options.filter((c) => c.projectId === projectId).map((c) => <option key={c.userId} value={c.userId}>{c.name}</option>)}
          </select>
        </Field>
        <Field label="วงเงิน (บาท)" error={fields.limit}><input inputMode="decimal" value={limit} onChange={(e) => setLimit(decimalOnly(e.target.value))} required /></Field>
      </div>
      <div className="actions">
        <button type="submit" className="primary" disabled={isPending || !projectId || !custodianId || !(Number(limit) > 0)}>บันทึก</button>
        <button type="button" onClick={onClose}>ยกเลิก</button>
      </div>
    </form>
  )
}
