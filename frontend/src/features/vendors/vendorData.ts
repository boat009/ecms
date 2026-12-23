import { useQuery } from '@tanstack/react-query'
import { api, unwrap, type Schemas } from '../../api/client'

export const VENDOR_TYPES: Record<Schemas['VendorType'], string> = { SUPPLIER: 'ผู้ขายวัสดุ', SUBCONTRACTOR: 'ผู้รับเหมาช่วง', BOTH: 'ผู้ขายและผู้รับเหมาช่วง' }

export const BANKS: Record<string, string> = {
  BBL: 'กรุงเทพ', KBANK: 'กสิกรไทย', KTB: 'กรุงไทย', TTB: 'ทหารไทยธนชาต', SCB: 'ไทยพาณิชย์', BAY: 'กรุงศรีอยุธยา', KKP: 'เกียรตินาคินภัทร', CIMBT: 'ซีไอเอ็มบี ไทย',
  TISCO: 'ทิสโก้', UOBT: 'ยูโอบี', LHFG: 'แลนด์ แอนด์ เฮ้าส์', ICBCT: 'ไอซีบีซี (ไทย)', GSB: 'ออมสิน', BAAC: 'ธ.ก.ส.', GHB: 'อาคารสงเคราะห์', ISBT: 'อิสลามแห่งประเทศไทย',
}

export const useVendor = (id: string | undefined) =>
  useQuery({ queryKey: ['vendor', id], queryFn: () => unwrap(api.GET('/api/v1/vendors/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })
