import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { api, unwrap, type Schemas } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Table } from '../../components/Table'
import { Empty, ErrorNote, Field, Loading, PageHeader, Status } from '../../components/ui'
import { formatDate, todayInBangkok } from '../../lib/format'
import { useAction, useSave } from '../../lib/useSave'

export function DelegationsPage() {
  const [adding, setAdding] = useState(false)
  const { data, error } = useQuery({ queryKey: ['delegations'], queryFn: () => unwrap(api.GET('/api/v1/delegations')) })
  const revoke = useAction((id: string) => unwrap(api.POST('/api/v1/delegations/{id}/revoke', { params: { path: { id } } })))
  const creator = can(useMe(), 'delegation', 'CREATE')
  return (
    <>
      <PageHeader title="มอบอำนาจอนุมัติ" detail="ให้ผู้อื่นอนุมัติแทนชั่วคราว เช่น ช่วงลางาน ชื่อผู้อนุมัติแทนบันทึกไว้กับเอกสารทุกฉบับ"
        actions={creator && !adding && <button type="button" className="primary" onClick={() => setAdding(true)}>มอบอำนาจ</button>} />
      {adding && <DelegationForm onClose={() => setAdding(false)} />}
      <ErrorNote error={error ?? revoke.error} />
      {!data && !error && <Loading />}
      {data?.length === 0 && <Empty>ยังไม่มีการมอบอำนาจ</Empty>}
      {!!data?.length && (
        <Table rows={data} rowKey={(d) => d.id} columns={[
          { head: 'บทบาท', cell: (d) => <>{d.roleName}<div className="muted">{d.reason}</div></> },
          { head: 'ผู้มอบ', cell: (d) => d.fromName },
          { head: 'ผู้รับมอบ', cell: (d) => d.toName },
          { head: 'ช่วงเวลา', cell: (d) => `${formatDate(d.validFrom)} ถึง ${formatDate(d.validUntil)}` },
          { head: 'อนุมัติแทนแล้ว', num: true, cell: (d) => `${d.used} ครั้ง` },
          { head: 'สถานะ', cell: (d) => <><Status value={d.status} />{d.canRevoke && <div className="row-actions"><button type="button" className="danger" disabled={revoke.isPending} aria-label={`เพิกถอนอำนาจ ${d.roleName} ของ ${d.toName}`} onClick={() => revoke.mutate(d.id)}>เพิกถอน</button></div>}</> },
        ]} />
      )}
    </>
  )
}

function DelegationForm({ onClose }: { onClose: () => void }) {
  const options = useQuery({ queryKey: ['delegation-options'], queryFn: () => unwrap(api.GET('/api/v1/delegations/options')) })
  const [form, setForm] = useState<Schemas['DelegationInput']>({ roleCode: '', toUserId: '', validFrom: todayInBangkok(), validUntil: '', reason: '' })
  const { save, isPending, error, fields } = useSave((body: Schemas['DelegationInput'], key) => unwrap(api.POST('/api/v1/delegations', { params: { header: { 'Idempotency-Key': key } }, body })), onClose)
  if (options.error) return <ErrorNote error={options.error} />
  if (!options.data) return <Loading />
  const role = options.data.find((o) => o.roleCode === form.roleCode) ?? options.data[0]
  if (!role) return <Empty>คุณไม่มีบทบาทที่มอบอำนาจได้</Empty>
  const body = { ...form, roleCode: role.roleCode }
  return (
    <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save(body) }}>
      <h2>มอบอำนาจ</h2>
      <p className="muted">ผู้รับมอบต้องอยู่สายงานเดียวกันและมีระดับเท่ากันหรือสูงกว่า และมอบต่อไม่ได้</p>
      <ErrorNote error={error} />
      <div className="grid">
        <Field label="บทบาทที่มอบ" error={fields.roleCode}>
          <select value={role.roleCode} onChange={(e) => setForm({ ...form, roleCode: e.target.value, toUserId: '' })}>{options.data.map((o) => <option key={o.roleCode} value={o.roleCode}>{o.roleName}</option>)}</select>
        </Field>
        <Field label="ผู้รับมอบ" error={fields.toUserId}>
          <select value={form.toUserId} onChange={(e) => setForm({ ...form, toUserId: e.target.value })}>
            <option value="">{role.delegates.length ? 'เลือกผู้รับมอบ' : 'ไม่มีผู้ที่รับมอบได้'}</option>
            {role.delegates.map((d) => <option key={d.userId} value={d.userId}>{d.name} ({d.role})</option>)}
          </select>
        </Field>
        <Field label="ตั้งแต่วันที่" error={fields.validFrom}><input type="date" min={todayInBangkok()} value={form.validFrom} onChange={(e) => setForm({ ...form, validFrom: e.target.value })} /></Field>
        <Field label="ถึงสิ้นวันที่" error={fields.validUntil}><input type="date" min={form.validFrom} value={form.validUntil} onChange={(e) => setForm({ ...form, validUntil: e.target.value })} /></Field>
      </div>
      <Field label="เหตุผล" error={fields.reason}><input value={form.reason} onChange={(e) => setForm({ ...form, reason: e.target.value })} /></Field>
      <div className="actions">
        <button type="submit" className="primary" disabled={isPending || !form.toUserId || !form.validFrom || !form.validUntil || !form.reason.trim()}>มอบอำนาจ</button>
        <button type="button" onClick={onClose}>ยกเลิก</button>
      </div>
    </form>
  )
}
