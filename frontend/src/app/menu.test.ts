import { expect, test } from 'vitest'
import type { Me } from './auth'
import { menuFor } from './menu'

test('เมนูแสดงเฉพาะที่มีสิทธิ์อ่าน และทะเบียนคู่ค้าสำหรับผู้ส่งคำขอ', () => {
  const me: Me = { id: '1', name: 'สโตร์', roles: [], hidesCost: true, mfa: false, permissions: { site_pr: ['CREATE', 'READ'], vendor: ['CREATE'], po: ['CREATE'] } }
  expect(menuFor(me).flatMap((g) => g.items.map((i) => i.path))).toEqual(['/', '/approvals', '/my-documents', '/notifications', '/projects', '/requisitions', '/vendors'])
})
