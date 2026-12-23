import { useQuery } from '@tanstack/react-query'
import { api, unwrap } from '../../api/client'

export const useTimeline = () => useQuery({ queryKey: ['timeline'], queryFn: () => unwrap(api.GET('/api/v1/timeline')) })

export const useBaseline = (id: string | undefined | null) =>
  useQuery({ queryKey: ['baseline', id], queryFn: () => unwrap(api.GET('/api/v1/schedule-baselines/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })

export const useBaselines = () => useQuery({ queryKey: ['baselines'], queryFn: () => unwrap(api.GET('/api/v1/schedule-baselines')) })
