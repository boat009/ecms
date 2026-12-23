import { useQuery } from '@tanstack/react-query'
import { api, unwrap } from '../../api/client'

export const useItem = (id: string | undefined) =>
  useQuery({ queryKey: ['item', id], queryFn: () => unwrap(api.GET('/api/v1/items/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })
