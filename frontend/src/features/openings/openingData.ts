import { useQuery } from '@tanstack/react-query'
import { api, unwrap, type Schemas } from '../../api/client'

export const SCOPES: Record<Schemas['OpeningBalanceSummary']['scope'], string> = { PROJECT: 'ต้นทุนโครงการ', STOCK: 'สินค้าคงคลัง' }

export const useOpening = (id: string | undefined) =>
  useQuery({ queryKey: ['opening', id], queryFn: () => unwrap(api.GET('/api/v1/opening-balances/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })
