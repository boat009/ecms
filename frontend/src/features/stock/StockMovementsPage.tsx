import { useQuery } from '@tanstack/react-query'
import { useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { useMe } from '../../app/auth'
import { Table } from '../../components/Table'
import { Empty, ErrorNote, Loading, PageHeader } from '../../components/ui'
import { formatBaht, formatDate, formatQty } from '../../lib/format'
import { useStock, useWarehouses, warehouseLabel } from '../../lib/useItems'

const TYPES: Record<Schemas['MovementType'], string> = {
  PO_RECEIPT: 'รับจากผู้ขาย', VENDOR_RETURN: 'คืนผู้ขาย', SHIP_OUT: 'ส่งออก', TRANSIT_IN: 'เข้าระหว่างทาง', TRANSIT_OUT: 'ออกจากระหว่างทาง', TRANSFER_RECEIPT: 'รับโอน',
  ISSUE: 'เบิกใช้', SITE_RETURN: 'รับคืนจากไซต์', WRITE_OFF: 'ตัดสูญหาย', COUNT_GAIN: 'นับเกิน', OPENING: 'ยอดยกมา',
}

export function StockMovementsPage() {
  const { warehouseId = '', itemId = '' } = useParams()
  const me = useMe()
  const warehouses = useWarehouses()
  const stock = useStock(warehouseId)
  const list = useQuery({ queryKey: ['movements', warehouseId, itemId], queryFn: () => unwrap(api.GET('/api/v1/stock/movements', { params: { query: { warehouseId, itemId } } })) })
  const row = stock.data?.find((s) => s.itemId === itemId)
  const house = warehouses.data?.find((w) => w.id === warehouseId)
  const signed = (value: string, format: (v: string) => string) => <span className={value.startsWith('-') ? 'over' : ''}>{value.startsWith('-') ? '' : '+'}{format(value)}</span>
  return (
    <>
      <PageHeader title={row?.itemName ?? 'ความเคลื่อนไหวสินค้า'} detail={`ความเคลื่อนไหวล่าสุดใน${house ? (house.kind === 'SITE' ? ` ${house.name}` : warehouseLabel(house)) : 'คลัง'}`} />
      <ErrorNote error={list.error ?? stock.error} />
      {list.isPending && <Loading />}
      {list.data?.length === 0 && <Empty>{row?.counting ? 'ซ่อนไว้ระหว่างตรวจนับ' : 'ยังไม่มีความเคลื่อนไหว'}</Empty>}
      {!!list.data?.length && (
        <Table rows={list.data} rowKey={(m) => m.id}
          columns={[
            { head: 'วันที่', cell: (m) => formatDate(m.documentDate) },
            { head: 'รายการ', cell: (m) => <>{TYPES[m.type]}<div className="muted">{m.sourceNo}</div></> },
            { head: 'WBS', cell: (m) => m.wbsCode ?? '-' },
            { head: 'จำนวน', num: true, cell: (m) => signed(m.qty, formatQty) },
            !me.hidesCost && { head: 'มูลค่า (บาท)', num: true, cell: (m) => m.value && signed(m.value, formatBaht) },
            { head: 'ผู้ทำ', cell: (m) => m.createdBy },
          ]} />
      )}
    </>
  )
}
