import { useQuery } from '@tanstack/react-query'
import { api, unwrap, type Schemas } from '../../api/client'

export const VARIATION_KINDS: Record<Schemas['VariationSummary']['kind'], string> = { ADDITION: 'งานเพิ่ม', OMISSION: 'งานลด', REWORK: 'งานแก้ไข (เบิกลูกค้าไม่ได้)' }

export const useVariation = (id: string | undefined) =>
  useQuery({ queryKey: ['variation', id], queryFn: () => unwrap(api.GET('/api/v1/variation-orders/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })
