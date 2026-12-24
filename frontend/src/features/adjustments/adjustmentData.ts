import { useQuery } from '@tanstack/react-query'
import { api, unwrap, type Schemas } from '../../api/client'

export const ADJUSTMENT_KINDS: Record<Schemas['AdjustmentKind'], string> = {
  WRITE_OFF_SITE: 'ตัดสูญหายที่ไซต์', WRITE_OFF_HQ: 'ตัดสูญหายคลัง HQ', WRITE_DOWN: 'ตั้งค่าเผื่อมูลค่าลดลง', WRITE_DOWN_REVERSAL: 'กลับรายการค่าเผื่อ',
}

export const useAdjustment = (id: string | undefined) =>
  useQuery({ queryKey: ['adjustment', id], queryFn: () => unwrap(api.GET('/api/v1/stock-adjustments/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })
