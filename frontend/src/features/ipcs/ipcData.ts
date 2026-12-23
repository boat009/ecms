import { useQuery } from '@tanstack/react-query'
import { api, unwrap } from '../../api/client'

export const useIpc = (id: string | undefined) =>
  useQuery({ queryKey: ['ipc', id], queryFn: () => unwrap(api.GET('/api/v1/ipcs/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })
