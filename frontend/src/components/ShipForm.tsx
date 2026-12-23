import { useState } from 'react'
import type { Schemas } from '../api/client'
import { decimalOnly } from '../lib/decimal'
import { todayInBangkok } from '../lib/format'
import { ErrorNote, Field } from './ui'

/** บันทึกส่งของออกจากคลังต้นทาง ใช้ทั้งใบเบิกคลัง HQ และใบโอน */
export function ShipForm({ withFreight, isPending, error, onShip }: { withFreight: boolean; isPending: boolean; error: unknown; onShip: (input: Schemas['ShipInput']) => void }) {
  const [freight, setFreight] = useState('')
  const [documentDate, setDocumentDate] = useState(todayInBangkok())
  return (
    <form className="card form" onSubmit={(e) => { e.preventDefault(); onShip({ freight: freight || '0', documentDate }) }}>
      <h2>ส่งของออกจากคลัง</h2>
      <ErrorNote error={error} withFields />
      <div className="grid">
        <Field label="วันที่ส่ง"><input type="date" max={todayInBangkok()} value={documentDate} onChange={(e) => setDocumentDate(e.target.value)} required /></Field>
        {withFreight && <Field label="ค่าขนส่ง (บาท)"><input inputMode="decimal" value={freight} placeholder="0" onChange={(e) => setFreight(decimalOnly(e.target.value))} /></Field>}
      </div>
      {withFreight && <p className="muted">ระบบปันค่าขนส่งเข้าต้นทุนวัสดุตามมูลค่า</p>}
      <div className="actions"><button type="submit" className="primary" disabled={isPending}>บันทึกส่งของ</button></div>
    </form>
  )
}
