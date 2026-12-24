import { useQuery } from '@tanstack/react-query'
import { api, unwrap, type Schemas } from '../api/client'
import type { ItemOption } from '../components/ItemLines'

/** สินค้าที่เปิดใช้งาน สำหรับช่องเลือกในฟอร์ม */
function useItemOptions(type: Schemas['ItemType']) {
  const items = useQuery({ queryKey: ['items'], queryFn: () => unwrap(api.GET('/api/v1/items')) })
  const options = (items.data ?? []).filter((i) => i.itemType === type).map((i): ItemOption => ({ id: i.id, unit: i.unit, label: `${i.code} ${i.name} ${i.spec}` }))
  return { options, error: items.error }
}

export const useConsumables = () => useItemOptions('CONSUMABLE')
export const useReusables = () => useItemOptions('REUSABLE')

/** ยอดของคลัง ไม่ระบุคลังคือคลัง HQ */
export const useStock = (warehouseId?: string, enabled = true) =>
  useQuery({
    queryKey: ['stock', warehouseId ?? 'HQ'],
    queryFn: () => unwrap(api.GET('/api/v1/stock', { params: { query: warehouseId ? { warehouseId } : {} } })),
    enabled,
  })

export const useWarehouses = () => useQuery({ queryKey: ['warehouses'], queryFn: () => unwrap(api.GET('/api/v1/warehouses')) })

export const warehouseLabel = (w: Schemas['Warehouse']) => (w.kind === 'SITE' ? w.name : { HQ: 'คลัง HQ', IN_TRANSIT: 'ของระหว่างทาง' }[w.kind])

/** ของพร้อมจ่ายของ WBS หนึ่งในคลังไซต์ สำหรับช่องเลือกในใบเบิกใช้และใบโอน */
export function useSiteStock(projectId: string, wbsId: string) {
  const warehouses = useWarehouses()
  const warehouseId = warehouses.data?.find((w) => w.projectId === projectId)?.id
  const stock = useStock(warehouseId, !!warehouseId && wbsId !== '')
  const rows = stock.data?.filter((s) => s.wbsId === wbsId) ?? []
  const options = rows.filter((s) => s.available === null || Number(s.available) > 0).map((s): ItemOption => ({ id: s.itemId, unit: s.unit, label: `${s.itemCode} ${s.itemName}` }))
  return { rows, options, empty: !!stock.data && options.length === 0, error: warehouses.error ?? stock.error }
}
