import { useQuery } from '@tanstack/react-query'
import { api, unwrap } from '../../api/client'

export const WORKER_KINDS = { LABOR: 'แรงงาน', MACHINE: 'เครื่องจักร' }

export const useTimesheet = (id: string | undefined) =>
  useQuery({ queryKey: ['timesheet', id], queryFn: () => unwrap(api.GET('/api/v1/timesheets/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })
