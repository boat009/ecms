/** หน้ารายละเอียดของเอกสารแต่ละชนิดในกล่องรออนุมัติ */
const PATHS: Record<string, string> = {
  SITE_PR: '/requisitions',
  ITEM: '/items',
  VENDOR: '/vendors',
  CLIENT_CONTRACT: '/contracts',
  BOQ: '/boq',
  HQ_INVENTORY_BUDGET: '/hq-budgets',
  HQ_PR: '/hq-requisitions',
  PO: '/purchase-orders',
  PO_SINGLE_SOURCE: '/purchase-orders',
  GR: '/goods-receipts',
  STO: '/transfers',
  MR: '/material-requisitions',
  SITE_TO_SITE: '/transfers',
  CONSUMABLE_RETURN: '/transfers',
  WRITE_OFF: '/stock-adjustments',
  WRITE_DOWN: '/stock-adjustments',
  REBASELINE: '/timeline/baselines',
  DAILY_REPORT: '/daily-reports',
  SUBCON_CONTRACT: '/subcontracts',
  SUBCON_IPC: '/ipcs',
  RETENTION_RELEASE: '/retention-releases',
  VO: '/variation-orders',
  UNAPPROVED_VO: '/variation-orders',
  REWORK: '/variation-orders',
  INSPECTION: '/inspections',
  TIMESHEET: '/timesheets',
  EQUIPMENT_REQUEST: '/equipment/transfers',
  EQUIPMENT_LOSS: '/equipment/losses',
  RENTAL_RATE: '/equipment/rates',
  MATCH_EXCEPTION: '/payables',
  AP_PAYMENT: '/payments',
  AR_BILLING: '/billings',
  PETTY_CASH: '/petty-cash',
  BUDGET_TRANSFER: '/budget-transfers',
  EAC: '/eac',
  ONEROUS_PROVISION: '/closing/provisions',
  PERIOD_REOPEN: '/closing/reopens',
  OPENING_BALANCE: '/opening-balances',
  CONTROL_PARAMETER: '/settings/parameters/changes',
  TOA_VERSION: '/settings/toa',
  AP_INVOICE: '/payables',
  STOCK_COUNT: '/stock-counts',
  SAFETY_REPORT: '/safety-reports',
  BANK_EXPORT: '/bank-exports',
  GL_BATCH: '/gl',
  PROJECT: '/projects',
  USER: '/settings/users',
}

const LABELS: Record<string, string> = {
  SITE_PR: 'ใบขอซื้อหน้างาน', HQ_PR: 'ใบขอซื้อเติมคลัง HQ', PO: 'ใบสั่งซื้อ', PO_SINGLE_SOURCE: 'ใบสั่งซื้อ (รายเดียว)', GR: 'ใบรับของ', VENDOR: 'คู่ค้า', ITEM: 'รหัสสินค้า',
  CLIENT_CONTRACT: 'สัญญาลูกค้า', BOQ: 'BOQ', HQ_INVENTORY_BUDGET: 'งบคลังกลาง', MR: 'ใบเบิกคลัง HQ', STO: 'ใบโอนคลัง HQ', SITE_TO_SITE: 'ใบโอนระหว่างไซต์', CONSUMABLE_RETURN: 'ใบคืนคลัง HQ', ISSUE: 'เบิกใช้หน้างาน',
  STOCK_COUNT: 'ใบตรวจนับ', WRITE_OFF: 'ใบตัดของสูญหาย', WRITE_DOWN: 'ค่าเผื่อมูลค่าลดลง', EQUIPMENT_REQUEST: 'ใบยืมคืนอุปกรณ์', EQUIPMENT_LOSS: 'อุปกรณ์หายหรือชำรุด', RENTAL_RATE: 'อัตราค่าเช่าอุปกรณ์', EQUIPMENT_RENTAL: 'ค่าเช่าอุปกรณ์',
  REBASELINE: 'แผนงาน', DAILY_REPORT: 'รายงานประจำวัน', INSPECTION: 'ตรวจคุณภาพ', SAFETY_REPORT: 'ความปลอดภัย', TIMESHEET: 'ใบลงเวลา',
  SUBCON_CONTRACT: 'สัญญาผู้รับเหมาช่วง', SUBCON_IPC: 'งวดงาน IPC', RETENTION_RELEASE: 'คืนเงินประกันผลงาน', VO: 'งานเพิ่ม-ลด (VO)', UNAPPROVED_VO: 'ประมาณการ VO', REWORK: 'งานแก้ไข',
  AP_INVOICE: 'ใบแจ้งหนี้', MATCH_EXCEPTION: 'ปลดล็อกใบแจ้งหนี้', AP_PAYMENT: 'ใบสั่งจ่าย', BANK_EXPORT: 'ไฟล์ธนาคาร', AR_BILLING: 'ใบวางบิล', GUARANTEE: 'หนังสือค้ำประกัน', PETTY_CASH: 'เงินสดย่อย', PETTY_CASH_FUND: 'วงเงินสดย่อย',
  BUDGET_TRANSFER: 'โอนงบ', EAC: 'ประมาณการต้นทุน', ONEROUS_PROVISION: 'สำรองสัญญาขาดทุน', PERIOD_REOPEN: 'ขอเปิดงวด', ACCOUNTING_PERIOD: 'งวดบัญชี', OPENING_BALANCE: 'ยอดยกมา', GL_BATCH: 'ชุดใบสำคัญบัญชี', COA_MAPPING: 'ผังบัญชี',
  PROJECT: 'โครงการ', WBS: 'รหัส WBS', USER: 'ผู้ใช้', ROLE: 'บทบาท', EMPLOYEE: 'ข้อมูลพนักงานจาก HR', DELEGATION: 'มอบอำนาจ', CONTROL_PARAMETER: 'พารามิเตอร์ควบคุม', TOA_VERSION: 'ตาราง TOA',
  CONTROL_EXCEPTION: 'รายการผิดปกติ', ACCESS_REVIEW: 'ทบทวนสิทธิ์', REQUEST: 'คำขอที่ระบบไม่ยอมให้ทำ',
}

export const docLabel = (docType: string) => LABELS[docType] ?? docType

/** false เมื่อเอกสารชนิดนั้นไม่มีหน้าของตนเอง */
export const hasDocPage = (docType: string) => docType in PATHS

/** หน้าที่การแจ้งเตือนพาไป ไม่มีเมื่อเอกสารชนิดนั้นไม่มีหน้าของตนเอง */
export const notificationPath = (n: { link: string | null; docType: string | null; docId: string | null }) =>
  n.docType && n.docId && PATHS[n.docType] ? docPath(n.docType, n.docId) : n.link

export const docPath = (docType: string, docId: string) => `${PATHS[docType] ?? '/approvals'}/${docId}`

const FIELD_GROUPS: Record<string, string> = {
  lines: 'บรรทัดที่',
  milestones: 'งวดที่',
  guarantees: 'หนังสือค้ำประกันที่',
  quotations: 'คู่เทียบที่',
  tasks: 'งานที่',
}

/** แปลงชื่อช่องจาก API เช่น lines.0.qty เป็น "บรรทัดที่ 1" */
export function fieldLabel(field: string): string {
  const [group = '', index = ''] = field.split('.')
  return FIELD_GROUPS[group] && index ? `${FIELD_GROUPS[group]} ${Number(index) + 1}: ` : ''
}
