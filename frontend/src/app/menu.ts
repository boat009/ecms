import type { Me } from './auth'
import { can } from './auth'

export interface MenuItem {
  path: string
  label: string
  resource?: string
  /** ข้อกำหนดใน SRS ของหน้าที่ยังไม่พัฒนา */
  planned?: string
}

export const MENU: { group: string; items: MenuItem[] }[] = [
  { group: 'งานของฉัน', items: [{ path: '/approvals', label: 'รออนุมัติ' }] },
  {
    group: 'โครงการ',
    items: [
      { path: '/projects', label: 'โครงการและงบประมาณ', resource: 'site_pr' },
      { path: '/contracts', label: 'สัญญาลูกค้า', resource: 'project', planned: 'FR-1.0' },
      { path: '/timeline', label: 'แผนงาน (Gantt)', resource: 'timeline', planned: 'FR-2.1 ถึง FR-2.3' },
      { path: '/boq', label: 'BOQ และ Control Budget', resource: 'boq', planned: 'FR-0.1' },
      { path: '/variation-orders', label: 'งานเพิ่ม-ลด (VO)', resource: 'vo', planned: 'FR-4.1' },
    ],
  },
  {
    group: 'จัดซื้อและคลัง',
    items: [
      { path: '/requisitions', label: 'ใบขอซื้อหน้างาน', resource: 'site_pr' },
      { path: '/purchase-orders', label: 'ใบสั่งซื้อ', resource: 'po', planned: 'FR-3.3' },
      { path: '/goods-receipts', label: 'ตรวจรับของ', resource: 'gr', planned: 'FR-3.4' },
      { path: '/stock', label: 'คลังและใบเบิก-โอน', resource: 'stock', planned: 'FR-3.5 และ FR-3.7' },
      { path: '/vendors', label: 'คู่ค้า', resource: 'vendor', planned: 'FR-3.1' },
      { path: '/subcontracts', label: 'ผู้รับเหมาช่วงและ IPC', resource: 'subcon_ipc', planned: 'FR-3.6' },
    ],
  },
  {
    group: 'บัญชีและระบบ',
    items: [
      { path: '/payables', label: 'เจ้าหนี้และจ่ายเงิน', resource: 'ap_payment', planned: 'FR-5.1' },
      { path: '/billings', label: 'วางบิลลูกค้า', resource: 'ar_billing', planned: 'FR-5.4' },
      { path: '/petty-cash', label: 'เงินสดย่อย', resource: 'petty_cash', planned: 'FR-5.7' },
      { path: '/closing', label: 'EAC และปิดงวด', resource: 'eac', planned: 'FR-5.2, FR-5.3 และ FR-5.5' },
      { path: '/settings', label: 'ตั้งค่าและ TOA', resource: 'settings', planned: 'SRS 4.1 หมายเหตุ 9' },
    ],
  },
]

export const menuFor = (me: Me) =>
  MENU.map((g) => ({ ...g, items: g.items.filter((i) => !i.resource || can(me, i.resource, 'READ')) })).filter((g) => g.items.length > 0)
