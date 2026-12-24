import { useQuery } from '@tanstack/react-query'
import { api, unwrap, type Schemas } from '../../api/client'

export const VOUCHER_KINDS: Record<Schemas['PettyCashVoucherSummary']['kind'], string> = { EXPENSE: 'ค่าใช้จ่าย', REPLENISHMENT: 'เบิกชดเชยวงเงิน' }

export const CATEGORIES: Record<string, string> = {
  FUEL: 'น้ำมันเชื้อเพลิง', MATERIAL: 'วัสดุสิ้นเปลือง', TRANSPORT: 'ค่าเดินทางและขนส่ง', TOOLS: 'เครื่องมือและอุปกรณ์', MEALS: 'อาหารและเครื่องดื่ม', UTILITIES: 'น้ำ ไฟ โทรศัพท์', REPAIR: 'ซ่อมแซม', OTHER: 'อื่น ๆ',
}

export const useFunds = () => useQuery({ queryKey: ['petty-cash-funds'], queryFn: () => unwrap(api.GET('/api/v1/petty-cash/funds')) })

export const useVoucher = (id: string | undefined) =>
  useQuery({ queryKey: ['petty-cash-voucher', id], queryFn: () => unwrap(api.GET('/api/v1/petty-cash/vouchers/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })
