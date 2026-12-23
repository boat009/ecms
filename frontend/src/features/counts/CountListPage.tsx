import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { api, unwrap } from '../../api/client'
import { hasRole, isSiteStaff, useMe } from '../../app/auth'
import { Register } from '../../components/Table'
import { ErrorNote, Field, Status } from '../../components/ui'
import { formatDate } from '../../lib/format'
import { useWarehouses, warehouseLabel } from '../../lib/useItems'
import { useSave } from '../../lib/useSave'

export function CountListPage() {
  const me = useMe()
  const [starting, setStarting] = useState(false)
  const keeper = isSiteStaff(me) || hasRole(me, 'WAREHOUSE_OFFICER')
  const list = useQuery({ queryKey: ['counts'], queryFn: () => unwrap(api.GET('/api/v1/stock-counts')) })
  return (
    <Register title="ตรวจนับ" detail="ผู้นับไม่เห็นยอดในระบบ และต้องมีบัญชีหรือ Internal Audit ร่วมยืนยัน"
      actions={keeper && !starting && <button type="button" className="primary" onClick={() => setStarting(true)}>เริ่มตรวจนับ</button>}
      list={list} text={(n) => `${n.docNo} ${n.warehouseName} ${n.counter} ${n.witness}`} empty="ยังไม่มีการตรวจนับ"
      columns={[
        { head: 'เลขที่', cell: (n) => <Link to={`/stock-counts/${n.id}`}>{n.docNo}</Link> },
        { head: 'คลัง', cell: (n) => n.warehouseName },
        { head: 'วันที่', cell: (n) => formatDate(n.countDate) },
        { head: 'ผู้นับ', cell: (n) => n.counter },
        { head: 'ผู้ร่วมนับ', cell: (n) => n.witness },
        { head: 'สถานะ', cell: (n) => <Status value={n.status} /> },
      ]}>
      {starting && <StartForm onClose={() => setStarting(false)} />}
    </Register>
  )
}

function StartForm({ onClose }: { onClose: () => void }) {
  const me = useMe()
  const navigate = useNavigate()
  const [warehouseId, setWarehouseId] = useState('')
  const [witnessId, setWitnessId] = useState('')
  const warehouses = useWarehouses()
  const witnesses = useQuery({ queryKey: ['witnesses'], queryFn: () => unwrap(api.GET('/api/v1/stock-counts/witnesses')) })
  const { save, isPending, error, fields } = useSave(
    (body: { warehouseId: string; witnessId: string }, key) => unwrap(api.POST('/api/v1/stock-counts', { params: { header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`/stock-counts/${saved.id}`),
  )
  const mine = warehouses.data?.filter((w) => (w.kind === 'HQ' ? hasRole(me, 'WAREHOUSE_OFFICER') : w.kind === 'SITE' && isSiteStaff(me))) ?? []
  return (
    <form className="card form" onSubmit={(e) => { e.preventDefault(); save({ warehouseId, witnessId }) }}>
      <h2>เริ่มตรวจนับ</h2>
      <ErrorNote error={warehouses.error ?? witnesses.error ?? error} />
      <div className="grid">
        <Field label="คลังที่นับ" error={fields.warehouseId}>
          <select value={warehouseId} onChange={(e) => setWarehouseId(e.target.value)} required>
            <option value="">เลือกคลัง</option>
            {mine.map((w) => <option key={w.id} value={w.id}>{warehouseLabel(w)}</option>)}
          </select>
        </Field>
        <Field label="ผู้ร่วมนับ" error={fields.witnessId}>
          <select value={witnessId} onChange={(e) => setWitnessId(e.target.value)} required>
            <option value="">เลือกผู้ร่วมนับ</option>
            {witnesses.data?.map((w) => <option key={w.id} value={w.id}>{w.name} ({w.role})</option>)}
          </select>
        </Field>
      </div>
      <p className="note warn">ระหว่างนับ คลังนี้จะรับและจ่ายของไม่ได้จนกว่าจะส่งผลนับ</p>
      <div className="actions">
        <button type="submit" className="primary" disabled={isPending || !warehouseId || !witnessId}>เริ่มนับและพักคลัง</button>
        <button type="button" onClick={onClose}>ยกเลิก</button>
      </div>
    </form>
  )
}
