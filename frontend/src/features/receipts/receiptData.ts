import { useQuery } from '@tanstack/react-query'
import { api, unwrap, type Schemas } from '../../api/client'

export const useReceivable = (kind: Schemas['ReceiptKind'], enabled = true) =>
  useQuery({ queryKey: ['receivable', kind], queryFn: () => unwrap(api.GET('/api/v1/goods-receipts/receivable-orders', { params: { query: { kind } } })), enabled })
