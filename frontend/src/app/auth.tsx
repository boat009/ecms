import { useQuery } from '@tanstack/react-query'
import { createContext, use } from 'react'
import { api, unwrap, type Schemas } from '../api/client'

export type Me = Schemas['Me']

export const useMeQuery = () => useQuery({ queryKey: ['me'], queryFn: () => unwrap(api.GET('/api/v1/me')), staleTime: Infinity })

export const MeContext = createContext<Me | null>(null)

export function useMe(): Me {
  const me = use(MeContext)
  if (!me) throw new Error('useMe ใช้ได้เฉพาะในหน้าที่เข้าสู่ระบบแล้ว')
  return me
}

/** ใช้ซ่อนเมนูและปุ่มเท่านั้น เซิร์ฟเวอร์ตรวจสิทธิ์ซ้ำทุกครั้ง */
export const can = (me: Me, resource: string, action: Me['permissions'][string][number]) => me.permissions[resource]?.includes(action) ?? false

export const hasRole = (me: Me, ...codes: string[]) => me.roles.some((r) => codes.includes(r.code))

/** คลังไซต์และหน้างาน ผู้ดูแลของในคลังไซต์ */
export const isSiteStaff = (me: Me) => hasRole(me, 'SITE_STORE', 'SITE_ENGINEER', 'FOREMAN')
