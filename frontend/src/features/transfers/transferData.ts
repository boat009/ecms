import { useQuery } from '@tanstack/react-query'
import { api, unwrap, type Schemas } from '../../api/client'

export const TRANSFER_KINDS: Record<Schemas['TransferKind'], string> = { HQ_TO_SITE: 'คลัง HQ ไปไซต์', SITE_TO_SITE: 'ไซต์ไปไซต์', SITE_TO_HQ: 'คืนคลัง HQ' }

export const useTransfer = (id: string | undefined) =>
  useQuery({ queryKey: ['transfer', id], queryFn: () => unwrap(api.GET('/api/v1/transfers/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })
