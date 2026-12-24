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
}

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
