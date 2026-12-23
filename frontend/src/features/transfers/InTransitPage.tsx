import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { hasRole, isSiteStaff, useMe } from '../../app/auth'
import { ItemCell, Table } from '../../components/Table'
import { Empty, ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { sum } from '../../lib/decimal'
import { formatBaht, formatDate, formatQty, todayInBangkok } from '../../lib/format'

/** อุปกรณ์หมุนเวียนใช้คลังระหว่างทางเดียวกัน แต่มีหน้าเอกสารของตัวเอง */
const movementPath = (x: { transferId: string; reusable: boolean }) => `${x.reusable ? '/equipment/transfers' : '/transfers'}/${x.transferId}`

export function InTransitPage() {
  const me = useMe()
  const [asOf, setAsOf] = useState(todayInBangkok())
  const list = useQuery({ queryKey: ['in-transit', asOf], queryFn: () => unwrap(api.GET('/api/v1/transfers/in-transit', { params: { query: { asOf } } })), enabled: asOf !== '' })
  // คิวของขาดเป็นงานของส่วนกลาง ผู้ใช้หน้างานดูสถานะได้จากใบโอนแต่ละใบ
  const central = !isSiteStaff(me) && !hasRole(me, 'PM', 'QC_ENGINEER')
  const missing = useQuery({ queryKey: ['discrepancies'], queryFn: () => unwrap(api.GET('/api/v1/transfers/discrepancies')), enabled: central })
  return (
    <>
      <PageHeader title="ของระหว่างทาง" detail="ใช้กระทบยอดสินค้าระหว่างทางตอนปิดงวด" />
      <div className="filters"><Field label="ณ สิ้นวันที่"><input type="date" max={todayInBangkok()} value={asOf} onChange={(e) => setAsOf(e.target.value)} /></Field></div>
      <ErrorNote error={list.error ?? missing.error} />
      {list.isLoading && <Loading />}
      {list.data?.length === 0 && <Empty>ไม่มีของระหว่างทาง ณ วันนั้น</Empty>}
      {!!list.data?.length && (
        <Table rows={list.data} rowKey={(x) => x.transferId + x.itemCode}
          columns={[
            { head: 'ใบโอน', cell: (x) => <Link to={movementPath(x)}>{x.docNo}</Link> },
            { head: 'เส้นทาง', cell: (x) => <>{x.fromName}<div className="muted">ไป {x.toName}</div></> },
            { head: 'สินค้า', cell: (x) => <ItemCell name={x.itemName} code={x.itemCode} /> },
            { head: 'จำนวน', num: true, cell: (x) => `${formatQty(x.qty)} ${x.unit}` },
            { head: 'ส่งเมื่อ', cell: (x) => formatDate(x.shippedOn) },
            !me.hidesCost && { head: 'มูลค่า (บาท)', num: true, cell: (x) => x.value && formatBaht(x.value) },
          ]}
          foot={!me.hidesCost && <tr><th colSpan={5}>รวม</th><td className="num">{formatBaht(sum(list.data.map((x) => x.value ?? '0'), 2))}</td></tr>} />
      )}
      {!!missing.data?.length && (
        <section className="card">
          <h2>ของขาดจากการรับโอน</h2>
          <Table rows={missing.data} rowKey={(d) => d.id}
            columns={[
              { head: 'ใบโอน', cell: (d) => <><Link to={movementPath(d)}>{d.docNo}</Link><div className="muted">{d.fromName} ไป {d.toName}</div></> },
              { head: 'สินค้า', cell: (d) => <ItemCell name={d.itemName} code={d.itemCode} /> },
              { head: 'ขาด', num: true, cell: (d) => `${formatQty(d.missingQty)} ${d.unit}` },
              !me.hidesCost && { head: 'มูลค่า (บาท)', num: true, cell: (d) => d.value && formatBaht(d.value) },
              {
                head: 'ดำเนินการ',
                cell: (d) => {
                  if (d.resolvedAt) return `ตัดบัญชีแล้ว ${formatDate(d.resolvedAt)}`
                  if (d.adjustmentId) return <Link to={`/stock-adjustments/${d.adjustmentId}`}>ดูใบตัดสูญหาย</Link>
                  return hasRole(me, 'WAREHOUSE_OFFICER') ? <Link className="button" to={`/stock-adjustments/new?kind=WRITE_OFF&discrepancy=${d.id}`}>ทำใบตัดสูญหาย</Link> : 'รอเจ้าหน้าที่คลังทำใบตัดสูญหาย'
                },
              },
            ]} />
        </section>
      )}
    </>
  )
}
