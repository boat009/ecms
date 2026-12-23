import { useQuery } from '@tanstack/react-query'
import { api, unwrap } from '../../api/client'

export const useRequisition = (id: string | undefined) =>
  useQuery({
    queryKey: ['requisition', id],
    queryFn: () => unwrap(api.GET('/api/v1/purchase-requisitions/{id}', { params: { path: { id: id ?? '' } } })),
    enabled: id !== undefined,
  })
