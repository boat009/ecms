import type { Schemas } from '../../api/client'

type Code = Schemas['HomeCard']

/** attention ทำให้ตัวเลขเด่นเมื่อมากกว่า 0 ใช้กับเรื่องที่ค้างหรือเสี่ยง */
interface CardInfo { label: string; path: string; unit?: string; money?: true; percent?: true; attention?: true }

export const CARDS: Record<Code, CardInfo> = {
  PROJECTS_ACTIVE: { label: 'โครงการที่ดำเนินอยู่', unit: 'โครงการ', path: '/projects' },
  BUDGET_NEAR_LIMIT: { label: 'โครงการที่ใช้งบเกิน 90%', unit: 'โครงการ', path: '/projects', attention: true },
  LOSS_PROJECTS: { label: 'โครงการที่คาดว่าขาดทุน', unit: 'โครงการ', path: '/closing', attention: true },
  MARGIN_PCT: { label: 'กำไรขั้นต้นคาดการณ์', path: '/closing', percent: true },
  REVENUE: { label: 'รายได้รับรู้สะสม', path: '/closing', money: true },
  EAC_DUE: { label: 'ยังไม่ทบทวน EAC เดือนนี้', unit: 'โครงการ', path: '/eac', attention: true },
  BOQ_OPEN: { label: 'BOQ ที่ยังไม่อนุมัติ', unit: 'ฉบับ', path: '/boq' },
  VO_WITH_CLIENT: { label: 'งานเพิ่ม-ลดที่รอลูกค้าตอบ', unit: 'ใบ', path: '/variation-orders', attention: true },
  IPC_PENDING: { label: 'งวดงานที่รออนุมัติ', unit: 'งวด', path: '/ipcs' },
  PR_TO_ORDER: { label: 'ใบขอซื้อที่รอออกใบสั่งซื้อ', unit: 'ใบ', path: '/requisitions', attention: true },
  PO_LATE: { label: 'ใบสั่งซื้อที่เลยวันส่งของ', unit: 'ใบ', path: '/purchase-orders', attention: true },
  VENDOR_REQUESTS: { label: 'คำขอเพิ่มคู่ค้า', unit: 'ราย', path: '/vendors', attention: true },
  GR_EXCEPTIONS: { label: 'ของรับเกินที่รอตัดสิน', unit: 'ใบ', path: '/goods-receipts', attention: true },
  LOW_STOCK: { label: 'สินค้าต่ำกว่าจุดสั่งซื้อ', unit: 'รายการ', path: '/stock', attention: true },
  MR_TO_SHIP: { label: 'ใบเบิกที่รอจัดส่ง', unit: 'ใบ', path: '/material-requisitions', attention: true },
  IN_TRANSIT: { label: 'ใบโอนระหว่างทาง', unit: 'ใบ', path: '/transfers/in-transit' },
  INSPECTIONS_OPEN: { label: 'ใบตรวจคุณภาพที่รอผล', unit: 'ใบ', path: '/inspections', attention: true },
  NCR_OPEN: { label: 'NCR ที่ยังไม่ปิด', unit: 'เรื่อง', path: '/inspections', attention: true },
  DAILY_REPORTS: { label: 'รายงานประจำวันที่รออนุมัติ', unit: 'ฉบับ', path: '/daily-reports', attention: true },
  TIMESHEETS: { label: 'ใบลงเวลาที่ยังไม่อนุมัติ', unit: 'ใบ', path: '/timesheets' },
  SAFETY_OPEN: { label: 'จุดเสี่ยงที่ยังไม่แก้ไข', unit: 'จุด', path: '/safety-reports', attention: true },
  PETTY_CASH: { label: 'ใบเงินสดย่อยที่ยังไม่อนุมัติ', unit: 'ใบ', path: '/petty-cash' },
  AP_ON_HOLD: { label: 'ใบแจ้งหนี้ที่ถูกพักจ่าย', unit: 'ใบ', path: '/payables', attention: true },
  PAYMENTS_TO_SEND: { label: 'ใบสั่งจ่ายที่รอส่งธนาคาร', unit: 'ใบ', path: '/bank-exports', attention: true },
  AR_OVERDUE: { label: 'ลูกหนี้เกินกำหนด', path: '/billings/aging', money: true, attention: true },
  EXCEPTIONS_OPEN: { label: 'รายการผิดปกติที่รอตรวจ', unit: 'รายการ', path: '/control-exceptions', attention: true },
  DENIED_WEEK: { label: 'คำขอที่ถูกปฏิเสธใน 7 วัน', unit: 'ครั้ง', path: '/audit-log?action=DENIED' },
  ACCESS_TO_REVIEW: { label: 'สิทธิ์ที่รอทบทวน', unit: 'สิทธิ์', path: '/access-reviews', attention: true },
  USERS_ACTIVE: { label: 'ผู้ใช้ที่ใช้งานอยู่', unit: 'คน', path: '/settings/users' },
  SETTINGS_PENDING: { label: 'การตั้งค่าที่รออนุมัติ', unit: 'เรื่อง', path: '/settings/parameters' },
  INTEGRATION_FAILED: { label: 'งานเชื่อมต่อที่ล้มเหลว', unit: 'รายการ', path: '/integrations', attention: true },
}

/** ปุ่มสร้างเอกสาร เรียงจากงานที่ทำบ่อย หน้าแรกแสดงสี่ปุ่มแรกที่ผู้ใช้มีสิทธิ์ */
export const QUICK = [
  { resource: 'site_pr', label: 'ขอซื้อ', path: '/requisitions/new' },
  { resource: 'gr', label: 'รับของ', path: '/goods-receipts/new' },
  { resource: 'po', label: 'ออกใบสั่งซื้อ', path: '/purchase-orders/new' },
  { resource: 'hq_pr', label: 'ขอซื้อเติมคลัง HQ', path: '/hq-requisitions/new' },
  { resource: 'inspection', label: 'ขอตรวจคุณภาพ', path: '/inspections/new' },
  { resource: 'safety', label: 'แจ้งจุดเสี่ยง', path: '/safety-reports/new' },
  { resource: 'ap_payment', label: 'บันทึกใบแจ้งหนี้', path: '/payables/new' },
  { resource: 'ar_billing', label: 'วางบิลลูกค้า', path: '/billings/new' },
  { resource: 'petty_cash', label: 'เบิกเงินสดย่อย', path: '/petty-cash/new' },
  { resource: 'boq', label: 'นำเข้า BOQ', path: '/boq/new' },
  { resource: 'vo', label: 'เปิดงานเพิ่ม-ลด', path: '/variation-orders/new' },
  { resource: 'eac', label: 'ทบทวน EAC', path: '/eac/new' },
  { resource: 'budget_transfer', label: 'ขอโอนงบ', path: '/budget-transfers/new' },
  { resource: 'project', label: 'เปิดโครงการ', path: '/projects/new' },
  { resource: 'vendor', label: 'เพิ่มคู่ค้า', path: '/vendors/new' },
  { resource: 'item', label: 'เพิ่มรหัสสินค้า', path: '/items/new' },
  { resource: 'settings', label: 'เพิ่มผู้ใช้', path: '/settings/users/new' },
]
