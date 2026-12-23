import { useQuery } from '@tanstack/react-query'
import { api, unwrap } from '../../api/client'

export const useMaterialRequisition = (id: string | undefined) =>
  useQuery({ queryKey: ['mr', id], queryFn: () => unwrap(api.GET('/api/v1/material-requisitions/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })
