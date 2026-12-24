import { useQuery } from '@tanstack/react-query'
import { api, unwrap } from '../../api/client'

export const useEac = (id: string | undefined) =>
  useQuery({ queryKey: ['eac', id], queryFn: () => unwrap(api.GET('/api/v1/eac-reviews/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })

export const useEacs = () => useQuery({ queryKey: ['eacs'], queryFn: () => unwrap(api.GET('/api/v1/eac-reviews')) })
