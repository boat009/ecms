import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Table } from '../../components/Table'
import { Empty, ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { formatBaht, formatDate, todayInBangkok } from '../../lib/format'
import { useSave } from '../../lib/useSave'
import { GUARANTEE_KINDS } from '../contracts/contractData'
import { ExpiryDate } from '../contracts/ExpiryDate'

type Guarantee = Schemas['GuaranteeRegisterRow']

export function GuaranteeListPage() {
  const me = useMe()
  const [editing, setEditing] = useState<Guarantee>()
  const list = useQuery({ queryKey: ['guarantees'], queryFn: () => unwrap(api.GET('/api/v1/guarantees')) })
  return (
    <>
      <PageHeader title="หนังสือค้ำประกัน (LG)" detail="ระบบแจ้งเตือน Senior PM และฝ่ายบัญชีล่วงหน้า 60, 30 และ 7 วันก่อนหมดอายุ" />
      <ErrorNote error={list.error} />
      {list.isPending && <Loading />}
      {editing && <GuaranteeForm key={editing.id} guarantee={editing} onClose={() => setEditing(undefined)} />}
      {list.data?.length === 0 && <Empty>ยังไม่มีหนังสือค้ำประกันในสัญญาที่อนุมัติแล้ว</Empty>}
      {!!list.data?.length && (
        <Table rows={list.data} rowKey={(g) => g.id}
          columns={[
            { head: 'หนังสือค้ำประกัน', cell: (g) => <>{g.bankName} {g.referenceNo}<div className="muted">{GUARANTEE_KINDS[g.kind]}</div></> },
            { head: 'สัญญา', cell: (g) => <><Link to={`/contracts/${g.contractId}`}>{g.contractNo}</Link><div className="muted">{g.projectCode} {g.projectName}</div></> },
            { head: 'วงเงิน (บาท)', num: true, cell: (g) => formatBaht(g.amount) },
            { head: 'หมดอายุ', cell: (g) => (g.releasedOn ? <>{formatDate(g.expiresOn)}<div className="muted">ได้คืนเมื่อ {formatDate(g.releasedOn)}</div></> : <ExpiryDate value={g.expiresOn} />) },
            can(me, 'contract', 'UPDATE') && { head: '', cell: (g) => !g.releasedOn && <button type="button" onClick={() => setEditing(g)}>ต่ออายุหรือบันทึกคืน</button> },
          ]} />
      )}
    </>
  )
}

function GuaranteeForm({ guarantee: g, onClose }: { guarantee: Guarantee; onClose: () => void }) {
  const [expiresOn, setExpiresOn] = useState(g.expiresOn)
  const [releasedOn, setReleasedOn] = useState('')
  const { save, isPending, error, fields } = useSave(
    (body: { expiresOn: string; releasedOn: string | null }) => unwrap(api.PUT('/api/v1/guarantees/{id}', { params: { path: { id: g.id } }, body })),
    onClose,
  )
  return (
    <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save({ expiresOn, releasedOn: releasedOn || null }) }}>
      <h2>{g.bankName} {g.referenceNo}</h2>
      <ErrorNote error={error} />
      <div className="grid">
        <Field label="วันหมดอายุ" error={fields.expiresOn} hint="แก้เมื่อธนาคารต่ออายุให้แล้ว ระบบเริ่มนับเตือนใหม่"><input type="date" value={expiresOn} onChange={(e) => setExpiresOn(e.target.value)} required /></Field>
        <Field label="วันที่ได้หนังสือคืนจากลูกค้า" error={fields.releasedOn} hint="เว้นว่างไว้ถ้ายังไม่ได้คืน"><input type="date" max={todayInBangkok()} value={releasedOn} onChange={(e) => setReleasedOn(e.target.value)} /></Field>
      </div>
      <div className="actions">
        <button type="submit" className="primary" disabled={isPending || (expiresOn === g.expiresOn && !releasedOn)}>บันทึก</button>
        <button type="button" onClick={onClose}>ยกเลิก</button>
      </div>
    </form>
  )
}
