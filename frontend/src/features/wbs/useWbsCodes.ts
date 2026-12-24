import { useQuery } from '@tanstack/react-query'
import { api, unwrap } from '../../api/client'

export const useWbsCodes = () => useQuery({ queryKey: ['wbs-codes'], queryFn: () => unwrap(api.GET('/api/v1/wbs-codes')) })
