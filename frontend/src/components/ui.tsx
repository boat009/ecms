import type { ReactNode } from 'react'
import { ApiError } from '../api/client'
import type { Schemas } from '../api/client'
import { fieldLabel } from '../lib/docs'

export function PageHeader({ title, detail, actions }: { title: string; detail?: ReactNode; actions?: ReactNode }) {
  return (
    <header className="page-header">
      <div>
        <h1>{title}</h1>
        {detail && <p>{detail}</p>}
      </div>
      {actions && <div className="actions">{actions}</div>}
    </header>
  )
}

const MAX_FIELD_ERRORS = 10

/** withFields ใช้ในหน้าที่ไม่มีช่องกรอกให้แสดงข้อผิดพลาดรายช่อง เช่น ปุ่มส่งอนุมัติ */
export function ErrorNote({ error, withFields }: { error: unknown; withFields?: boolean }) {
  if (!error) return null
  const fields = withFields && error instanceof ApiError ? Object.entries(error.fields) : []
  return (
    <div className="note bad" role="alert">
      {error instanceof ApiError ? error.message : 'เกิดข้อผิดพลาดในหน้านี้ โปรดโหลดใหม่'}
      {fields.length > 0 && (
        <ul>
          {fields.slice(0, MAX_FIELD_ERRORS).map(([field, message]) => <li key={field}>{fieldLabel(field)}{message}</li>)}
          {fields.length > MAX_FIELD_ERRORS && <li>และอีก {fields.length - MAX_FIELD_ERRORS} จุด</li>}
        </ul>
      )}
    </div>
  )
}

export const Field = ({ label, error, hint, children }: { label: string; error?: string | undefined; hint?: string; children: ReactNode }) => (
  <label className={error ? 'invalid' : ''}>
    {label}
    {children}
    {hint && <span className="muted hint">{hint}</span>}
    {error && <span className="field-error">{error}</span>}
  </label>
)

export const Loading = () => <p className="muted" role="status">กำลังโหลด</p>

export const Empty = ({ children }: { children: ReactNode }) => <p className="empty">{children}</p>

export type StatusCode =
  | Schemas['RequisitionStatus']
  | Schemas['ApprovalSlot']['status']
  | Schemas['DocStatus']
  | Schemas['ItemStatus']
  | Schemas['VendorStatus']
  | Schemas['BankAccountStatus']
  | Schemas['Project']['status']
  | Schemas['OrderStatus']
  | Schemas['ReceiptStatus']
  | Schemas['MRStatus']
  | Schemas['TransferStatus']
  | Schemas['CountStatus']
  | Schemas['BaselineStatus']
  | Schemas['DailyReportStatus']
  | Schemas['SubcontractSummary']['status']
  | Schemas['IPCSummary']['status']
  | Schemas['VariationSummary']['status']
  | Schemas['InspectionSummary']['status']
  | Schemas['SafetySummary']['status']
  | Schemas['EquipmentHolding']['status']
  | Schemas['APInvoiceStatus']
  | Schemas['APPaymentSummary']['status']
  | Schemas['ARBillingSummary']['status']
  | Schemas['OnerousProvisionSummary']['status']
  | Schemas['OpeningBalanceSummary']['status']
  | Schemas['ParameterChange']['status']
  | Schemas['ToaVersion']['status']
  | Schemas['UserAccount']['status']
  | Schemas['Delegation']['status']

const STATUS: Record<StatusCode, [label: string, tone: string]> = {
  DRAFT: ['ฉบับร่าง', ''],
  PENDING_APPROVAL: ['รออนุมัติ', 'warn'],
  PENDING_L1_APPROVAL: ['รอ PM อนุมัติ', 'warn'],
  RETURNED: ['ส่งกลับแก้ไข', 'warn'],
  REJECTED: ['ไม่อนุมัติ', 'bad'],
  APPROVED: ['อนุมัติแล้ว', 'ok'],
  ORDERED: ['ออก PO แล้ว', 'ok'],
  CANCELLED: ['ยกเลิก', ''],
  WAITING: ['รออนุมัติ', 'warn'],
  APPROVED_LOCKED: ['อนุมัติและล็อกแล้ว', 'ok'],
  ACTIVE: ['ใช้งาน', 'ok'],
  INACTIVE: ['ปิดใช้', ''],
  REQUESTED: ['คำขอใหม่', 'warn'],
  ON_HOLD_BANK: ['พักจ่ายเงิน รอตรวจบัญชี', 'bad'],
  SUPERSEDED: ['ถูกแทนที่', ''],
  READY_TO_ASSIGN: ['รอมอบหมาย PM', 'warn'],
  ON_HOLD: ['พักงาน', 'warn'],
  CLOSED: ['ปิดแล้ว', ''],
  PARTIALLY_RECEIVED: ['รับของบางส่วน', 'warn'],
  SHORT_CLOSED: ['ปิดยอดก่อนครบ', ''],
  VOIDED: ['ยกเลิก (Void)', 'bad'],
  POSTED: ['บันทึกแล้ว', 'ok'],
  EXCEPTION: ['รอตรวจส่วนที่รับเกิน', 'bad'],
  APPROVED_RESERVED: ['อนุมัติและจองแล้ว', 'ok'],
  SHIPPED: ['จัดส่งแล้ว', 'warn'],
  IN_TRANSIT: ['ระหว่างทาง', 'warn'],
  RECEIVED: ['รับครบแล้ว', 'ok'],
  DISCREPANCY_ON_HOLD: ['ของขาด รอตัดบัญชี', 'bad'],
  AUTO_RELEASED: ['หมดเวลาจอง ปล่อยของแล้ว', ''],
  COUNTING: ['กำลังนับ', 'warn'],
  SUBMITTED: ['รอผู้ร่วมนับยืนยัน', 'warn'],
  PARTIALLY_CERTIFIED: ['เบิกงวดบางส่วน', 'ok'],
  CERTIFIED: ['รับรองงวดแล้ว', 'ok'],
  POSTED_TO_AP: ['ตั้งเจ้าหนี้แล้ว', 'ok'],
  PENDING_INTERNAL_APPROVAL: ['รออนุมัติภายใน', 'warn'],
  SUBMITTED_TO_CLIENT: ['รอลูกค้าตอบ', 'warn'],
  UNAPPROVED_CLAIM: ['ตั้งประมาณการแล้ว รอลูกค้าตอบ', 'warn'],
  CLIENT_APPROVED: ['ลูกค้าอนุมัติ', 'ok'],
  CLIENT_REJECTED: ['ลูกค้าไม่อนุมัติ', 'bad'],
  QC_PASSED: ['QC ผ่าน', 'ok'],
  NCR_OPEN: ['NCR ค้างแก้ไข', 'bad'],
  NCR_CLOSED: ['ปิด NCR แล้ว', 'ok'],
  OPEN: ['ยังไม่แก้ไข', 'bad'],
  RESOLVED: ['แก้ไขแล้ว', 'ok'],
  ON_SITE: ['อยู่ที่ไซต์', 'ok'],
  RETURNING: ['ระหว่างส่งคืน', 'warn'],
  LOST: ['สูญหาย', 'bad'],
  RECONCILED: ['ยืนยันผลแล้ว', 'ok'],
  PENDING: ['รอเทียบเอกสาร', 'warn'],
  MATCHED: ['ผ่าน 3-Way Match', 'ok'],
  ON_HOLD_MATCH: ['พักจ่าย ตัวเลขไม่ตรง', 'bad'],
  UNLOCKED: ['ปลดล็อกแล้ว', 'ok'],
  EXPORTED_LOCKED: ['ส่งธนาคารแล้ว', 'ok'],
  PARTIALLY_PAID: ['ชำระบางส่วน', 'warn'],
  PAID: ['ชำระครบแล้ว', 'ok'],
  ETAX_ISSUED: ['ออก e-Tax แล้ว', 'ok'],
  ETAX_FAILED: ['ออก e-Tax ไม่สำเร็จ', 'bad'],
  LOCKED: ['อนุมัติและล็อกแล้ว', 'ok'],
  RETIRED: ['เลิกใช้แล้ว', ''],
  SUSPENDED: ['ระงับการใช้งาน', 'bad'],
  TERMINATED: ['พ้นสภาพ', ''],
  SCHEDULED: ['ยังไม่ถึงวันเริ่ม', 'warn'],
  EXPIRED: ['หมดเวลาแล้ว', ''],
  REVOKED: ['เพิกถอนแล้ว', 'bad'],
}

export const statusLabel = (value: StatusCode) => STATUS[value][0]

export function Status({ value }: { value: StatusCode }) {
  const [label, tone] = STATUS[value]
  return <span className={`tag ${tone}`}>{label}</span>
}

const TAGS: Record<string, string> = {
  OVER_BUDGET: 'เกินงบ',
  SPLIT_SUSPECTED: 'รวมยอดตามกฎ Anti-Splitting',
  OVER_PRICE: 'งบสูงกว่าราคาเสนอขาย',
  NOT_LOWEST: 'ไม่ใช่ราคาต่ำสุด',
  AMENDED: 'แก้ไขหลังอนุมัติ',
  OVER_PR: 'เกินจำนวนในใบขอซื้อ',
  DELIVERY_IMPACT: 'กระทบวันส่งมอบ',
}

export const Flags = ({ tags }: { tags: string[] }) => tags.map((t) => <span key={t} className="tag bad">{TAGS[t] ?? t}</span>)
