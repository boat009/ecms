import type { Schemas } from '../../api/client'
import { Field } from '../../components/ui'
import { digitsOnly } from '../../lib/decimal'
import { BANKS } from './vendorData'

type Bank = Schemas['BankInput']

/** บัญชีฉบับร่างหรือที่ถูกส่งกลับของผู้ใช้เอง เซิร์ฟเวอร์ส่งเลขเต็มมาเฉพาะรายการนี้ */
export function draftBank(vendor: Schemas['Vendor'] | undefined): Bank {
  const draft = vendor?.bankAccounts.find((b) => b.accountNo)
  return { bankCode: draft?.bankCode ?? '', accountName: draft?.accountName ?? '', accountNo: draft?.accountNo ?? '' }
}

export const BankFields = ({ value, onChange, fields }: { value: Bank; onChange: (bank: Bank) => void; fields: Record<string, string> }) => (
  <div className="grid">
    <Field label="ธนาคาร" error={fields['bank.bankCode']}>
      <select value={value.bankCode} onChange={(e) => onChange({ ...value, bankCode: e.target.value })}>
        <option value="">เลือกธนาคาร</option>
        {Object.entries(BANKS).map(([code, name]) => <option key={code} value={code}>{name}</option>)}
      </select>
    </Field>
    <Field label="ชื่อบัญชี" error={fields['bank.accountName']}><input value={value.accountName} onChange={(e) => onChange({ ...value, accountName: e.target.value })} /></Field>
    <Field label="เลขที่บัญชี" error={fields['bank.accountNo']}>
      <input inputMode="numeric" autoComplete="off" value={value.accountNo} onChange={(e) => onChange({ ...value, accountNo: digitsOnly(e.target.value) })} />
    </Field>
  </div>
)
