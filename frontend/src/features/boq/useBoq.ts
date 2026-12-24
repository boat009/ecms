import { useQuery } from '@tanstack/react-query'
import { api, unwrap } from '../../api/client'

export const useBoq = (id: string | undefined) =>
  useQuery({ queryKey: ['boq', id], queryFn: () => unwrap(api.GET('/api/v1/boqs/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })
