import { useQuery } from '@tanstack/react-query'
import { api, unwrap } from '../../api/client'

export const useHQBudget = (id: string | undefined) =>
  useQuery({ queryKey: ['hq-budget', id], queryFn: () => unwrap(api.GET('/api/v1/hq-budgets/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })
