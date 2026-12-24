import { docLabel } from '../../lib/docs'
import { formatBaht, formatDate } from '../../lib/format'

const ACTIONS: Record<string, string> = {
  CREATE: 'สร้าง', UPDATE: 'แก้ไข', SUBMIT: 'ส่งอนุมัติ', SUBMIT_FOR_SYSTEM: 'ส่งใบที่ระบบร่าง', APPROVED: 'อนุมัติ', REJECTED: 'ไม่อนุมัติ', RETURNED: 'ส่งกลับแก้ไข', CANCEL: 'ยกเลิก', CANCELLED: 'ยกเลิก', VOIDED: 'ยกเลิก (Void)', SHORT_CLOSED: 'ปิดยอดก่อนครบ',
  REASSIGN: 'ย้ายผู้อนุมัติ', ESCALATE: 'ส่งต่อเพราะเกินเวลา', DENIED: 'ถูกปฏิเสธ', LOGIN: 'เข้าสู่ระบบ', LOGOUT: 'ออกจากระบบ', TERMINATE: 'ปิดบัญชีพนักงานลาออก', HR_SYNC: 'รับข้อมูลจาก HR',
  SET_BANK_ACCOUNT: 'ตั้งบัญชีธนาคาร', SET_REORDER_LEVEL: 'ตั้งจุดสั่งซื้อ', SET_ROLES: 'กำหนดบทบาท', SET_STATUS: 'เปลี่ยนสถานะ', SET_APPROVERS: 'กำหนดผู้อนุมัติ', REVOKE: 'เพิกถอน', REVIEW: 'ตรวจทาน', RESOLVE: 'แก้ไขแล้ว', RESOLVE_EXCEPTION: 'ตัดสินของรับเกิน',
  SUBSTITUTE_RECEIVER: 'รับของแทน', RECEIPT: 'รับของ', VENDOR_RETURN: 'คืนผู้ขาย', SHIP: 'จัดส่ง', RECEIVE: 'รับ', INSPECT: 'ตรวจสภาพ', COUNT: 'ตรวจนับ', AUTO_RELEASE: 'ปล่อยของที่จองเกินเวลา',
  SEND_ETAX: 'ส่ง e-Tax', ETAX_ISSUED: 'ออก e-Tax แล้ว', ETAX_FAILED: 'ออก e-Tax ไม่สำเร็จ', RESEND: 'ส่งใหม่', SEND_FAILED: 'ส่งไม่สำเร็จ', POST: 'ลงบัญชี', POST_TO_AP: 'ตั้งเจ้าหนี้', EXPORT: 'ส่งออกไฟล์', DOWNLOAD: 'ดาวน์โหลด', CONFIRM_PAID: 'ยืนยันการจ่าย', VOID_RECEIPT: 'ยกเลิกการรับชำระ', UPDATE_TAX_ID: 'แก้เลขผู้เสียภาษี',
  ADD_PHOTO: 'เพิ่มรูป', REMOVE_PHOTO: 'ลบรูป', PURGE_PHOTOS: 'ลบรูปที่พ้นระยะเก็บ', ADD_MEMBER: 'เพิ่มคนในทีม', REMOVE_MEMBER: 'นำคนออกจากทีม', ASSIGN_PM: 'มอบหมาย PM', RECOGNIZE: 'รับรู้รายได้', CLOSE: 'ปิดงวด', REOPEN: 'เปิดงวดใหม่', CLOSE_NCR: 'ปิด NCR', AMEND: 'แก้ไขหลังอนุมัติ',
  SUBMITTED_TO_CLIENT: 'ส่งให้ลูกค้า', UNAPPROVED_CLAIM: 'ตั้งประมาณการ VO', CLIENT_APPROVED: 'ลูกค้าอนุมัติ', CLIENT_REJECTED: 'ลูกค้าไม่อนุมัติ',
}
export const actionLabel = (action: string) => ACTIONS[action] ?? action

const KEYS: Record<string, string> = {
  amount: 'ยอด', total: 'ยอดรวม', gross: 'ยอดก่อนหัก', net: 'ยอดสุทธิ', value: 'มูลค่า', freight: 'ค่าขนส่ง', routed_amount: 'ยอดรวมที่ใช้เลือกผู้อนุมัติ', wht: 'ภาษีหัก ณ ที่จ่าย', selling: 'ราคาขาย', debit: 'เดบิต', credit: 'เครดิต', limit: 'วงเงิน', old_limit: 'วงเงินเดิม',
  reason: 'เหตุผล', note: 'หมายเหตุ', comment: 'ความเห็น', message: 'ข้อความ', lines: 'จำนวนบรรทัด', name: 'ชื่อ', old_name: 'ชื่อเดิม', kind: 'ชนิด', type: 'ชนิด', code: 'รหัส', status: 'สถานะ', from: 'จาก', to: 'ไปยัง', role: 'บทบาท', user: 'ผู้ใช้', was: 'เดิม', key: 'รายการ', old_value: 'ค่าเดิม',
  qty: 'จำนวน', received: 'รับ', counted: 'นับได้', expected: 'ยอดตามระบบ', result: 'ผล', decision: 'ผลตรวจ', resolution: 'วิธีแก้', reference: 'เลขอ้างอิง', period: 'งวด', year: 'ปี', work_date: 'วันที่ทำงาน', report_date: 'วันที่รายงาน', delivery_date: 'วันส่งมอบ', start_date: 'วันเริ่ม', end_date: 'วันสิ้นสุด',
  paid_on: 'วันที่จ่าย', received_on: 'วันที่รับ', from_date: 'ตั้งแต่', until_date: 'ถึง', photo: 'รูป', photos: 'จำนวนรูป', payments: 'จำนวนใบสั่งจ่าย', tasks: 'จำนวนงาน', mfa: 'ยืนยันตัวตนแบบ MFA', delayed_sync: 'ส่งช้ากว่า 24 ชม.', clock_suspect: 'นาฬิกาเครื่องผิดปกติ',
  granted: 'ให้บทบาท', revoked: 'ถอนบทบาท', email: 'อีเมล', vendor_type: 'ประเภทคู่ค้า', tax_id: 'เลขผู้เสียภาษี', invoice_no: 'เลขที่ใบแจ้งหนี้', contract_no: 'เลขที่สัญญา', delivery_note_no: 'เลขที่ใบส่งของ', bank_code: 'ธนาคาร', last4: 'เลขบัญชี 4 ตัวท้าย', account_name: 'ชื่อบัญชี', custodian: 'ผู้ถือเงิน', old_custodian: 'ผู้ถือเงินเดิม',
  toa: 'TOA', step: 'ขั้นที่', tags: 'ป้ายเตือน', error: 'ข้อผิดพลาด', employee_id: 'รหัสพนักงาน', primary: 'ผู้อนุมัติหลัก', alternates: 'ผู้แทน', method: 'คำสั่ง', sha256: 'SHA-256', senior_pm: 'Senior PM', old_senior_pm: 'Senior PM เดิม', client: 'ลูกค้า', risk: 'ความเสี่ยง', billing: 'ใบวางบิล', po: 'ใบสั่งซื้อ', sto: 'ใบโอน', file: 'ไฟล์', hold_reason: 'เหตุที่พักจ่าย',
}
const MONEY = new Set(['amount', 'total', 'gross', 'net', 'value', 'freight', 'routed_amount', 'wht', 'selling', 'debit', 'credit', 'limit', 'old_limit', 'from_total', 'erp_debit', 'erp_credit', 'depreciation', 'maintenance'])
const NUMBER = /^-?\d+(\.\d+)?$/
const DAY = /^\d{4}-\d{2}-\d{2}$/

function text(key: string, value: unknown, names: Record<string, string>): string {
  if (typeof value === 'boolean') return value ? 'ใช่' : 'ไม่'
  if (Array.isArray(value)) return value.map((v) => text(key, v, names)).join(', ')
  if (typeof value === 'object' && value !== null) return Object.entries(value).map(([k, v]) => `${KEYS[k] ?? k} ${text(k, v, names)}`).join(' · ')
  const s = String(value)
  if (names[s]) return names[s]
  if (MONEY.has(key) && NUMBER.test(s)) return `${formatBaht(s)} บาท`
  if (DAY.test(s)) return formatDate(s)
  return key === 'type' || key === 'kind' ? docLabel(s) : s
}

/** แปลง detail เป็นคู่ชื่อกับค่าที่คนอ่านได้ ตัดค่าว่างและค่า "ไม่" ที่ไม่บอกอะไร */
export const detailItems = (detail: Record<string, unknown>, names: Record<string, string>) =>
  Object.entries(detail)
    .filter(([, v]) => v !== null && v !== '' && v !== false && !(Array.isArray(v) && v.length === 0))
    .map(([k, v]): [string, string] => [KEYS[k] ?? k, text(k, v, names)])
