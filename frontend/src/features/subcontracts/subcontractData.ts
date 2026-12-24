import { useQuery } from '@tanstack/react-query'
import { api, unwrap } from '../../api/client'

export const useSubcontract = (id: string | undefined) =>
  useQuery({ queryKey: ['subcontract', id], queryFn: () => unwrap(api.GET('/api/v1/subcontracts/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })

export const contractNo = (c: { docNo: string; revision: number }) => (c.revision > 0 ? `${c.docNo} แก้ไขครั้งที่ ${c.revision}` : c.docNo)

/** สัญญาที่ยังทำงานอยู่ สำหรับเบิกงวดและผูกผลตรวจ QC ไม่มียอดเงินเมื่อผู้ใช้ไม่มีสิทธิ์เห็นต้นทุน */
export const useBillable = (enabled = true) =>
  useQuery({ queryKey: ['billable'], queryFn: () => unwrap(api.GET('/api/v1/subcontracts/billable')), enabled })
