import { useQuery } from '@tanstack/react-query'
import { api, unwrap, type Schemas } from '../../api/client'

export const BILLING_KINDS: Record<Schemas['ARBillingSummary']['kind'], string> = { ADVANCE: 'เงินล่วงหน้า', PROGRESS: 'งวดงาน', RETENTION: 'เงินประกันผลงานคืน' }

export const AGING_BUCKETS: Record<Schemas['AgingBucketCode'], string> = { CURRENT: 'ยังไม่ครบกำหนด', D1_30: 'เกิน 1-30 วัน', D31_60: 'เกิน 31-60 วัน', D61_90: 'เกิน 61-90 วัน', OVER_90: 'เกิน 90 วัน' }

export const useBilling = (id: string | undefined) =>
  useQuery({ queryKey: ['ar-billing', id], queryFn: () => unwrap(api.GET('/api/v1/ar-billings/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })
