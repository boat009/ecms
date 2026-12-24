import { useQuery } from '@tanstack/react-query'
import { api, unwrap } from '../../api/client'

export const useBudgetTransfer = (id: string | undefined) =>
  useQuery({ queryKey: ['budget-transfer', id], queryFn: () => unwrap(api.GET('/api/v1/budget-transfers/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })
