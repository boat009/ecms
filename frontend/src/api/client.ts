import createClient from 'openapi-fetch'
import type { components, paths } from './schema'

export type Schemas = components['schemas']

export const api = createClient<paths>()

export class ApiError extends Error {
  readonly status: number
  readonly code: string
  readonly fields: Record<string, string>

  constructor(status: number, body: Partial<Schemas['Error']> | undefined) {
    super(body?.message ?? 'ติดต่อระบบไม่ได้ โปรดลองใหม่')
    this.status = status
    this.code = body?.code ?? 'UNKNOWN'
    this.fields = body?.fields ?? {}
  }
}

/** คืนข้อมูลเมื่อสำเร็จ และโยน ApiError เมื่อไม่สำเร็จ เพื่อให้ TanStack Query จัดการ error แบบเดียวกันทุกหน้า */
export async function unwrap<T>(request: Promise<{ data?: T; error?: unknown; response: Response }>): Promise<T> {
  const { data, error, response } = await request.catch(() => {
    throw new ApiError(0, undefined)
  })
  if (!response.ok) throw new ApiError(response.status, typeof error === 'object' ? (error as Schemas['Error']) : undefined)
  return data as T
}
