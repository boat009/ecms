import type { Me } from './auth'
import { can } from './auth'

export interface MenuItem {
  path: string
  label: string
  resource?: string
  /** แสดงให้ผู้ที่สร้างได้แต่อ่านทั้งทะเบียนไม่ได้ด้วย หน้านั้นแสดงเฉพาะรายการของตนเอง */
  creators?: true
  /** ข้อกำหนดใน SRS ของหน้าที่ยังไม่พัฒนา */
  planned?: string
}

export const MENU: { group: string; items: MenuItem[] }[] = [
  { group: 'งานของฉัน', items: [{ path: '/approvals', label: 'รออนุมัติ' }] },
  {
    group: 'โครงการ',
    items: [
      { path: '/projects', label: 'โครงการและงบประมาณ', resource: 'site_pr' },
      { path: '/contracts', label: 'สัญญาลูกค้า', resource: 'contract' },
      { path: '/timeline', label: 'แผนงาน (Gantt)', resource: 'timeline' },
      { path: '/daily-reports', label: 'รายงานประจำวัน', resource: 'timeline' },
      { path: '/boq', label: 'BOQ และ Control Budget', resource: 'boq' },
      { path: '/wbs', label: 'รหัส WBS', resource: 'wbs' },
      { path: '/variation-orders', label: 'งานเพิ่ม-ลด (VO)', resource: 'vo', creators: true },
    ],
  },
  {
    group: 'จัดซื้อ',
    items: [
      { path: '/requisitions', label: 'ใบขอซื้อหน้างาน', resource: 'site_pr' },
      { path: '/hq-requisitions', label: 'ใบขอซื้อเติมคลัง HQ', resource: 'hq_pr' },
      { path: '/purchase-orders', label: 'ใบสั่งซื้อ', resource: 'po' },
      { path: '/vendors', label: 'คู่ค้า', resource: 'vendor', creators: true },
      { path: '/subcontracts', label: 'สัญญาผู้รับเหมาช่วง', resource: 'subcon_contract', creators: true },
      { path: '/ipcs', label: 'งวดงานผู้รับเหมาช่วง (IPC)', resource: 'subcon_ipc' },
    ],
  },
  {
    group: 'หน้างาน',
    items: [
      { path: '/inspections', label: 'ตรวจคุณภาพ (QC)', resource: 'inspection' },
      { path: '/safety-reports', label: 'ความปลอดภัย', resource: 'safety' },
      { path: '/timesheets', label: 'ลงเวลาแรงงานและเครื่องจักร', resource: 'timesheet' },
    ],
  },
  {
    group: 'คลังสินค้า',
    items: [
      { path: '/goods-receipts', label: 'ตรวจรับของ', resource: 'gr' },
      { path: '/stock', label: 'สต็อกคงเหลือ', resource: 'stock' },
      { path: '/material-requisitions', label: 'ใบเบิกจากคลัง HQ', resource: 'stock' },
      { path: '/transfers', label: 'โอนย้ายและส่งคืน', resource: 'stock' },
      { path: '/material-issues', label: 'เบิกใช้หน้างาน', resource: 'stock' },
      { path: '/stock-counts', label: 'ตรวจนับ', resource: 'stock' },
      { path: '/stock-adjustments', label: 'ของสูญหายและค่าเผื่อ', resource: 'stock' },
      { path: '/equipment', label: 'อุปกรณ์หมุนเวียน', resource: 'equipment' },
      { path: '/hq-budgets', label: 'งบคลังกลาง', resource: 'hq_budget' },
      { path: '/items', label: 'รหัสสินค้า', resource: 'item' },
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
  MENU.map((g) => ({ ...g, items: g.items.filter((i) => !i.resource || can(me, i.resource, 'READ') || (i.creators && can(me, i.resource, 'CREATE'))) })).filter((g) => g.items.length > 0)
