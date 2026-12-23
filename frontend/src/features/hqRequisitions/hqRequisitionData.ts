import { useQuery } from '@tanstack/react-query'
import { api, unwrap } from '../../api/client'

export const useHQRequisition = (id: string | undefined) =>
  useQuery({ queryKey: ['hq-requisition', id], queryFn: () => unwrap(api.GET('/api/v1/hq-requisitions/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })
