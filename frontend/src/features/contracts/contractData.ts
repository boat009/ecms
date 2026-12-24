import { useQuery } from '@tanstack/react-query'
import { api, unwrap, type Schemas } from '../../api/client'

export const GUARANTEE_KINDS: Record<Schemas['GuaranteeKind'], string> = { ADVANCE: 'เงินล่วงหน้า', PERFORMANCE: 'ปฏิบัติตามสัญญา', RETENTION: 'ประกันผลงาน', BID: 'ยื่นซอง' }

export const useContract = (id: string | undefined) =>
  useQuery({ queryKey: ['contract', id], queryFn: () => unwrap(api.GET('/api/v1/contracts/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })
