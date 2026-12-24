import { useState } from 'react'
import { Link, useSearchParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { hasRole, useMe } from '../../app/auth'
import { ItemCell, Table } from '../../components/Table'
import { Empty, ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { decimalOnly } from '../../lib/decimal'
import { formatBaht, formatPrice, formatQty } from '../../lib/format'
import { useStock, useWarehouses, warehouseLabel } from '../../lib/useItems'
import { useAction } from '../../lib/useSave'

export function StockPage() {
  const me = useMe()
  const [query, setQuery] = useSearchParams()
  const [search, setSearch] = useState('')
  const [editing, setEditing] = useState<string>()
  const warehouses = useWarehouses()
  // ผู้ใช้หน้างานเห็นคลังของโครงการตัวเองก่อน ผู้ใช้ส่วนกลางเห็นคลัง HQ ก่อน
  const sites = warehouses.data?.filter((w) => w.kind === 'SITE') ?? []
  const home = hasRole(me, 'SITE_STORE', 'SITE_ENGINEER', 'FOREMAN', 'PM', 'QC_ENGINEER') ? sites[0] : undefined
  const house = warehouses.data?.find((w) => w.id === query.get('warehouse')) ?? home ?? warehouses.data?.find((w) => w.kind === 'HQ')
  const stock = useStock(house?.id, !!house)
  const hq = house?.kind === 'HQ'
  const keeper = hq && hasRole(me, 'WAREHOUSE_OFFICER', 'WAREHOUSE_MANAGER')
  const rows = stock.data?.filter((s) => `${s.itemCode} ${s.itemName} ${s.wbsCode ?? ''}`.toLowerCase().includes(search.trim().toLowerCase())) ?? []
  const low = (s: Schemas['StockRow']) => s.available !== null && s.reorderPoint !== null && Number(s.available) <= Number(s.reorderPoint)
  const edited = rows.find((s) => s.itemId === editing)
  const qty = (value: string | null) => (value === null ? 'ซ่อน' : formatQty(value))

  return (
    <>
      <PageHeader title="สต็อกคงเหลือ" detail="พร้อมจ่ายคือยอดในคลังหักส่วนที่จองไว้ให้ใบเบิกและใบโอน"
        actions={!me.hidesCost && <Link className="button" to="/stock/aging">รายงานอายุสต็อก</Link>} />
      <ErrorNote error={warehouses.error ?? stock.error} />
      <div className="filters">
        <Field label="คลัง">
          <select value={house?.id ?? ''} onChange={(e) => setQuery({ warehouse: e.target.value }, { replace: true })}>
            {warehouses.data?.map((w) => <option key={w.id} value={w.id}>{warehouseLabel(w)}</option>)}
          </select>
        </Field>
        <Field label="ค้นหา"><input type="search" value={search} onChange={(e) => setSearch(e.target.value)} /></Field>
      </div>
      {stock.isPending && <Loading />}
      {stock.data?.some((s) => s.counting) && <p className="note warn">คลังนี้กำลังตรวจนับโดยมีคุณร่วมนับ ระบบจึงซ่อนยอดจนกว่าจะส่งผลนับ</p>}
      {stock.data && rows.length === 0 && <Empty>{stock.data.length ? 'ไม่พบสินค้าที่ค้นหา' : 'ยังไม่มีของในคลังนี้'}</Empty>}
      {edited && <ReorderForm key={edited.itemId} row={edited} onClose={() => setEditing(undefined)} />}
      {rows.length > 0 && (
        <Table rows={rows} rowKey={(s) => `${s.itemId}${s.wbsId ?? ''}`}
          columns={[
            { head: 'สินค้า', cell: (s) => <><Link to={`/stock/${s.warehouseId}/${s.itemId}`}>{s.itemName}</Link><div className="muted">{s.itemCode}</div></> },
            house?.kind === 'SITE' && { head: 'WBS', cell: (s) => (s.wbsCode ? <ItemCell name={s.wbsCode} code={s.wbsName ?? ''} /> : '-') },
            { head: 'ในคลัง', num: true, cell: (s) => (s.onHand === null ? 'ซ่อน' : `${formatQty(s.onHand)} ${s.unit}`) },
            { head: 'จองไว้', num: true, cell: (s) => qty(s.reserved) },
            { head: 'พร้อมจ่าย', num: true, cell: (s) => <span className={low(s) ? 'over strong' : 'strong'}>{qty(s.available)}</span> },
            hq && { head: 'จุดสั่งซื้อ', num: true, cell: (s) => <>{s.reorderPoint ? formatQty(s.reorderPoint) : '-'}{low(s) && <div className="over">ถึงจุดสั่งซื้อ</div>}</> },
            !me.hidesCost && { head: 'ต้นทุนเฉลี่ย', num: true, cell: (s) => (s.averageCost ? formatPrice(s.averageCost) : '-') },
            !me.hidesCost && { head: 'มูลค่า (บาท)', num: true, cell: (s) => (s.value ? formatBaht(s.value) : '-') },
            keeper && { head: 'ดำเนินการ', cell: (s) => <button type="button" onClick={() => setEditing(s.itemId)}>ตั้งจุดสั่งซื้อ</button> },
          ]} />
      )}
    </>
  )
}

function ReorderForm({ row, onClose }: { row: Schemas['StockRow']; onClose: () => void }) {
  const [point, setPoint] = useState(row.reorderPoint ?? '')
  const [amount, setAmount] = useState(row.reorderQty ?? '')
  const save = useAction(() => unwrap(api.PUT('/api/v1/stock/reorder-level', { body: { itemId: row.itemId, reorderPoint: point || null, reorderQty: amount || null } })))
  return (
    <form className="card form" onSubmit={(e) => { e.preventDefault(); save.mutate(undefined, { onSuccess: onClose }) }}>
      <h2>จุดสั่งซื้อของ {row.itemName}</h2>
      <ErrorNote error={save.error} withFields />
      <div className="grid">
        <Field label={`สั่งซื้อเมื่อพร้อมจ่ายเหลือ (${row.unit})`}><input inputMode="decimal" autoFocus value={point} onChange={(e) => setPoint(decimalOnly(e.target.value))} /></Field>
        <Field label={`จำนวนที่สั่งต่อครั้ง (${row.unit})`}><input inputMode="decimal" value={amount} onChange={(e) => setAmount(decimalOnly(e.target.value))} /></Field>
      </div>
      <p className="muted">ระบบร่างใบขอซื้อเติมคลังให้เมื่อถึงจุดนี้ เว้นว่างทั้งสองช่องถ้าไม่ต้องการ</p>
      <div className="actions">
        <button type="submit" className="primary" disabled={save.isPending || !point !== !amount}>บันทึก</button>
        <button type="button" onClick={onClose}>ยกเลิก</button>
      </div>
    </form>
  )
}
