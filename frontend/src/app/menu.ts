import type { Me } from './auth'
import { can } from './auth'

export interface MenuItem {
  path: string
  label: string
  resource?: string
  /** แสดงให้ผู้ที่สร้างได้แต่อ่านทั้งทะเบียนไม่ได้ด้วย หน้านั้นแสดงเฉพาะรายการของตนเอง */
  creators?: true
}

export const MENU: { group: string; items: MenuItem[] }[] = [
  { group: 'งานของฉัน', items: [
    { path: '/', label: 'หน้าหลัก' },
    { path: '/approvals', label: 'รออนุมัติ' },
    { path: '/my-documents', label: 'เอกสารของฉัน' },
    { path: '/notifications', label: 'การแจ้งเตือน' },
    { path: '/delegations', label: 'มอบอำนาจอนุมัติ', resource: 'delegation' },
  ] },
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
    group: 'บัญชีและการเงิน',
    items: [
      { path: '/payables', label: 'เจ้าหนี้และใบแจ้งหนี้', resource: 'ap_payment' },
      { path: '/payments', label: 'ใบสั่งจ่าย', resource: 'ap_payment' },
      { path: '/bank-exports', label: 'ส่งไฟล์ธนาคาร', resource: 'gl' },
      { path: '/billings', label: 'วางบิลและลูกหนี้', resource: 'ar_billing' },
      { path: '/guarantees', label: 'หนังสือค้ำประกัน (LG)', resource: 'contract' },
      { path: '/petty-cash', label: 'เงินสดย่อย', resource: 'petty_cash' },
      { path: '/gl', label: 'ใบสำคัญบัญชี (JV) และ ERP', resource: 'gl' },
      { path: '/opening-balances', label: 'ยอดยกมา', resource: 'opening_balance' },
    ],
  },
  {
    group: 'ควบคุมต้นทุน',
    items: [
      { path: '/budget-transfers', label: 'โอนงบ', resource: 'budget_transfer', creators: true },
      { path: '/eac', label: 'ประมาณการต้นทุน (EAC)', resource: 'eac' },
      { path: '/closing', label: 'รับรู้รายได้และปิดงวด', resource: 'closing' },
    ],
  },
  {
    group: 'รายงานและตรวจสอบ',
    items: [
      { path: '/reports', label: 'รายงาน', resource: 'report' },
      { path: '/control-exceptions', label: 'รายการผิดปกติ', resource: 'control_exception' },
      { path: '/audit-log', label: 'Audit Log', resource: 'audit_log' },
      { path: '/sod-rules', label: 'กฎแบ่งแยกหน้าที่ (SoD)', resource: 'sod' },
      { path: '/access-reviews', label: 'ทบทวนสิทธิ์ผู้ใช้', resource: 'access_review' },
    ],
  },
  {
    group: 'ระบบ',
    items: [
      { path: '/integrations', label: 'การเชื่อมต่อภายนอก', resource: 'integration' },
      { path: '/settings/users', label: 'ผู้ใช้และบทบาท', resource: 'settings' },
      { path: '/settings/approvers', label: 'ผู้อนุมัติหลักและผู้แทน', resource: 'settings' },
      { path: '/settings/toa', label: 'ตารางอนุมัติ (TOA)', resource: 'settings' },
      { path: '/settings/parameters', label: 'พารามิเตอร์ควบคุม', resource: 'settings' },
    ],
  },
]

export const menuFor = (me: Me) =>
  MENU.map((g) => ({ ...g, items: g.items.filter((i) => !i.resource || can(me, i.resource, 'READ') || (i.creators && can(me, i.resource, 'CREATE'))) })).filter((g) => g.items.length > 0)
