import { useQuery } from '@tanstack/react-query'
import { api, unwrap, type Schemas } from '../../api/client'

export type ToaGroup = Schemas['ToaGroup']
export type ToaRole = Schemas['ToaRole']

export const useRoles = () => useQuery({ queryKey: ['roles'], queryFn: () => unwrap(api.GET('/api/v1/settings/roles')) })
export const useUsers = () => useQuery({ queryKey: ['users'], queryFn: () => unwrap(api.GET('/api/v1/settings/users')) })
export const useToaVersions = () => useQuery({ queryKey: ['toa-versions'], queryFn: () => unwrap(api.GET('/api/v1/settings/toa-versions')) })
export const useToaVersion = (id: string) => useQuery({ queryKey: ['toa-versions', id], queryFn: () => unwrap(api.GET('/api/v1/settings/toa-versions/{id}', { params: { path: { id } } })) })

export const TIERS: Record<string, string> = { L4: 'ผู้อนุมัติระดับ L4', L3: 'ผู้อนุมัติระดับ L3', L2: 'ผู้อนุมัติระดับ L2', L1: 'ผู้อนุมัติระดับ L1', MAKER: 'ผู้จัดทำเอกสาร', READ: 'ดูอย่างเดียว', SYSTEM: 'ผู้ดูแลระบบ' }

export const isApprover = (tier: string) => /^L\d$/.test(tier)

/** รหัสบทบาทเป็นชื่อไทย คืนรหัสเดิมระหว่างที่รายการบทบาทยังโหลดไม่เสร็จ */
export function useRoleName() {
  const { data } = useRoles()
  return (code: string) => data?.find((r) => r.code === code)?.name ?? code
}

export const groupKey = (g: Pick<ToaGroup, 'docType' | 'variant'>) => `${g.docType}/${g.variant}`
