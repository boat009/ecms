import { useQuery } from '@tanstack/react-query'
import { api, unwrap } from '../../api/client'

export const useOrder = (id: string | undefined) =>
  useQuery({ queryKey: ['order', id], queryFn: () => unwrap(api.GET('/api/v1/purchase-orders/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })

export const useOrderable = (enabled: boolean) =>
  useQuery({ queryKey: ['orderable'], queryFn: () => unwrap(api.GET('/api/v1/purchase-orders/orderable-requisitions')), enabled })

export const orderNo = (o: { docNo: string; revision: number }) => (o.revision > 0 ? `${o.docNo} แก้ไขครั้งที่ ${o.revision}` : o.docNo)
