import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { ItemCell, Table } from '../../components/Table'
import { Empty, ErrorNote, Loading, PageHeader } from '../../components/ui'
import { formatBaht, formatDate, formatQty } from '../../lib/format'

const BUCKETS = ['0-90 วัน', '91-180 วัน', '181-365 วัน', 'เกิน 365 วัน']

export function StockAgingPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['aging'], queryFn: () => unwrap(api.GET('/api/v1/stock/aging')) })
  return (
    <>
      <PageHeader title="รายงานอายุสต็อกคลัง HQ" detail="จำนวนคงเหลือแยกตามอายุนับจากวันรับเข้า ถือว่าของที่รับก่อนถูกจ่ายก่อน"
        actions={can(me, 'stock_valuation', 'CREATE') && <Link className="button primary" to="/stock-adjustments/new?kind=WRITE_DOWN">ตั้งค่าเผื่อมูลค่าลดลง</Link>} />
      <ErrorNote error={list.error} />
      {list.isPending && <Loading />}
      {list.data?.length === 0 && <Empty>ไม่มีของคงเหลือในคลัง HQ</Empty>}
      {!!list.data?.length && (
        <Table rows={list.data} rowKey={(a) => a.itemId}
          columns={[
            { head: 'สินค้า', cell: (a) => <ItemCell name={a.itemName} code={a.itemCode} /> },
            { head: 'คงเหลือ', num: true, cell: (a) => `${formatQty(a.onHand)} ${a.unit}` },
            ...BUCKETS.map((head, i) => ({ head, num: true, cell: (a: (typeof list.data)[number]) => <span className={i === 3 && Number(a.buckets[i]) > 0 ? 'over' : ''}>{formatQty(a.buckets[i] ?? '0')}</span> })),
            { head: 'มูลค่า (บาท)', num: true, cell: (a) => formatBaht(a.value) },
            { head: 'ค่าเผื่อ', num: true, cell: (a) => formatBaht(a.allowance) },
            { head: 'เบิกล่าสุด', cell: (a) => (a.lastIssue ? formatDate(a.lastIssue) : 'ไม่เคยเบิก') },
          ]} />
      )}
    </>
  )
}
