import type { Schemas } from '../../api/client'
import { Table } from '../../components/Table'
import { Field } from '../../components/ui'
import { decimalOnly, digitsOnly } from '../../lib/decimal'
import { formatPrice, formatQty } from '../../lib/format'

type Kind = Schemas['ControlParameter']['kind']
type Value = Schemas['ParameterValue']

const HINTS: Record<string, string> = {
  anti_split_window_days: 'เอกสารของคู่ค้าหรือหมวดเดียวกันที่ส่งภายในจำนวนวันนี้จะถูกรวมยอดก่อนเลือกผู้อนุมัติ',
  anti_split_mode: 'ใช้กับเอกสารที่รวมยอดแล้วเข้าวงเงินที่สูงกว่า',
  anti_split_po_match: 'เลือกว่าจะรวมใบสั่งซื้อของคู่ค้ารายเดียวกันเฉพาะในโครงการเดียวกัน หรือทุกโครงการ',
  approval_sla_hours: 'นับจากเวลาที่เอกสารถึงผู้อนุมัติ',
  reservation_expiry_days: 'ถ้าคลังยังไม่จัดส่งภายในจำนวนวันนี้ ระบบปล่อยของที่จองไว้',
  hq_gr_exception_reviewer_role: 'ผู้ตรวจสอบภายในเห็นรายการเหล่านี้เสมอ',
  match_price_tolerance_pct: 'ร้อยละของยอดเอกสาร ใช้ค่าที่ต่ำกว่าระหว่างร้อยละกับจำนวนเงินสูงสุด',
  match_price_tolerance_max: 'ใช้ค่าที่ต่ำกว่าระหว่างร้อยละกับจำนวนเงินสูงสุด',
  ecl_loss_rates: 'คูณกับยอดลูกหนี้คงค้างแต่ละช่วงอายุตอนปิดงวด',
}

const UNITS: Record<string, string> = { anti_split_window_days: 'วัน', reservation_expiry_days: 'วัน', match_price_tolerance_pct: '%', match_price_tolerance_max: 'บาท' }

const CHOICES: Record<string, string> = {
  AUTO_ESCALATE: 'ส่งขึ้นผู้อนุมัติตามยอดรวม', FLAG_AND_ALERT: 'ใช้ผู้อนุมัติตามยอดของใบ แต่ติดป้ายเตือน', PROJECT_VENDOR: 'คู่ค้าเดียวกันในโครงการเดียวกัน', VENDOR: 'คู่ค้าเดียวกันทุกโครงการ',
}

const LABELS: Record<string, string> = {
  SITE_PR: 'ใบขอซื้อหน้างาน', HQ_PR: 'ใบขอซื้อเติมคลัง HQ', MR: 'ใบเบิกจากคลัง HQ', PETTY_CASH: 'เงินสดย่อย', PO: 'ใบสั่งซื้อ', PO_SINGLE_SOURCE: 'ใบสั่งซื้อไม่มีคู่เทียบ',
  SUBCON_IPC: 'งวดงานผู้รับเหมาช่วง', VO: 'งานเพิ่ม-ลด', AP_PAYMENT: 'ใบสั่งจ่าย',
  CURRENT: 'ยังไม่ครบกำหนด', D1_30: 'เกิน 1 ถึง 30 วัน', D31_60: 'เกิน 31 ถึง 60 วัน', D61_90: 'เกิน 61 ถึง 90 วัน', OVER_90: 'เกิน 90 วัน',
}

export const parameterHint = (key: string) => HINTS[key]

const entries = (kind: Kind, value: Value): [string, unknown][] => {
  const order = Object.keys(LABELS)
  return kind === 'SLA_HOURS' || kind === 'ECL_RATES' ? Object.entries(value).sort(([a], [b]) => order.indexOf(a) - order.indexOf(b)) : []
}

export function ParameterValue({ name, kind, value, roleName }: { name: string; kind: Kind; value: Value; roleName: (code: string) => string }) {
  if (kind === 'SLA_HOURS') {
    return (
      <Table rows={entries(kind, value) as [string, [number, number]][]} rowKey={([doc]) => doc} columns={[
        { head: 'เอกสาร', cell: ([doc]) => LABELS[doc] ?? doc },
        { head: 'เตือน (ชม.)', num: true, cell: ([, hours]) => hours[0] },
        { head: 'ส่งต่อ (ชม.)', num: true, cell: ([, hours]) => hours[1] },
      ]} />
    )
  }
  if (kind === 'ECL_RATES') {
    return (
      <Table rows={entries(kind, value) as [string, number | string][]} rowKey={([bucket]) => bucket} columns={[
        { head: 'อายุหนี้', cell: ([bucket]) => LABELS[bucket] ?? bucket },
        { head: 'อัตรา (%)', num: true, cell: ([, rate]) => formatPrice(String(rate)) },
      ]} />
    )
  }
  const text = String(value)
  return <p className="value">{kind === 'CHOICE' ? (CHOICES[text] ?? roleName(text)) : `${formatQty(text)} ${UNITS[name] ?? ''}`}</p>
}

/** ค่าในฟอร์มเป็นข้อความทั้งหมด ชื่อช่องของกำหนดเวลาคือ ชนิดเอกสาร.ลำดับ */
export type Draft = Record<string, string>

export function toDraft(kind: Kind, value: Value): Draft {
  if (kind === 'SLA_HOURS') return Object.fromEntries(entries(kind, value).flatMap(([doc, hours]) => (hours as number[]).map((h, i) => [`${doc}.${i}`, String(h)])))
  if (kind === 'ECL_RATES') return Object.fromEntries(entries(kind, value).map(([bucket, rate]) => [bucket, String(rate)]))
  return { value: String(value) }
}

export function fromDraft(kind: Kind, draft: Draft): Value {
  if (kind === 'SLA_HOURS') return Object.fromEntries(slaDocs(draft).map((doc) => [doc, [Number(draft[`${doc}.0`]), Number(draft[`${doc}.1`])]]))
  if (kind === 'ECL_RATES') return draft
  return kind === 'INTEGER' ? Number(draft.value) : (draft.value ?? '')
}

const slaDocs = (draft: Draft) => [...new Set(Object.keys(draft).map((k) => k.slice(0, k.indexOf('.'))))]

export function ParameterInput({ parameter: p, draft, error, onChange, roleName }: {
  parameter: Schemas['ControlParameter']
  draft: Draft
  error: string | undefined
  onChange: (draft: Draft) => void
  roleName: (code: string) => string
}) {
  const input = (key: string, clean: (v: string) => string, label?: string) => (
    <input inputMode="decimal" aria-label={label} value={draft[key]} onChange={(e) => onChange({ ...draft, [key]: clean(e.target.value) })} />
  )
  if (p.kind === 'SLA_HOURS') {
    return (
      <div className="edit-table">
        <Table rows={slaDocs(draft)} rowKey={(doc) => doc} columns={[
          { head: 'เอกสาร', cell: (doc) => LABELS[doc] ?? doc },
          { head: 'เตือน (ชม.)', num: true, cell: (doc) => input(`${doc}.0`, digitsOnly, `ชั่วโมงเตือน ${LABELS[doc]}`) },
          { head: 'ส่งต่อ (ชม.)', num: true, cell: (doc) => input(`${doc}.1`, digitsOnly, `ชั่วโมงส่งต่อ ${LABELS[doc]}`) },
        ]} />
        {error && <span className="field-error">{error}</span>}
      </div>
    )
  }
  if (p.kind === 'ECL_RATES') {
    return (
      <>
        <div className="grid">{Object.keys(draft).map((bucket) => <Field key={bucket} label={`${LABELS[bucket]} (%)`}>{input(bucket, decimalOnly)}</Field>)}</div>
        {error && <span className="field-error">{error}</span>}
      </>
    )
  }
  if (p.kind === 'CHOICE') {
    return (
      <Field label="ค่าใหม่" error={error}>
        <select value={draft.value} onChange={(e) => onChange({ value: e.target.value })}>{p.options.map((o) => <option key={o} value={o}>{CHOICES[o] ?? roleName(o)}</option>)}</select>
      </Field>
    )
  }
  return <Field label={`ค่าใหม่ (${UNITS[p.key]})`} error={error}>{input('value', p.kind === 'INTEGER' ? digitsOnly : decimalOnly)}</Field>
}
