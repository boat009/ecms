import { useState } from 'react'
import type { Schemas } from '../../api/client'
import { ErrorNote, Field } from '../../components/ui'
import { useSave } from '../../lib/useSave'

type Input = Schemas['UserAccountInput']

export function UserForm({ existing, request, onSaved, submit }: {
  existing?: Schemas['UserAccount']
  request: (body: Input, key: string) => Promise<Schemas['UserAccount']>
  onSaved: (saved: Schemas['UserAccount']) => void
  submit: string
}) {
  const [initial] = useState<Input>(() => ({
    name: existing?.name ?? '', email: existing?.email ?? '', employeeId: existing?.employeeId ?? '', ssoSubject: existing?.ssoSubject ?? '', holdsBankToken: existing?.holdsBankToken ?? false,
  }))
  const [form, setForm] = useState(initial)
  const { save, isPending, error, fields } = useSave(request, onSaved)
  const text = (key: 'name' | 'email' | 'employeeId' | 'ssoSubject') => ({ value: form[key], onChange: (e: { target: { value: string } }) => setForm({ ...form, [key]: e.target.value }) })
  return (
    <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save(form) }}>
      <h2>ข้อมูลบัญชี</h2>
      <ErrorNote error={error} />
      <div className="grid">
        <Field label="ชื่อ-นามสกุล" error={fields.name}><input {...text('name')} /></Field>
        <Field label="อีเมล" error={fields.email}><input type="email" {...text('email')} /></Field>
        <Field label="รหัสพนักงาน" error={fields.employeeId} hint="ใช้จับคู่กับข้อมูลจากระบบ HR"><input {...text('employeeId')} /></Field>
        <Field label="รหัสบัญชี SSO" error={fields.ssoSubject} hint="ค่า sub ของบัญชีในระบบ SSO ถ้าไม่มีจะเข้าใช้ไม่ได้"><input autoComplete="off" {...text('ssoSubject')} /></Field>
      </div>
      <label className="check"><input type="checkbox" checked={form.holdsBankToken} onChange={(e) => setForm({ ...form, holdsBankToken: e.target.checked })} />ถือ Token อนุมัติจ่ายของธนาคาร</label>
      <button type="submit" className="primary fit" disabled={isPending || !form.name.trim() || !form.email.trim() || JSON.stringify(form) === JSON.stringify(initial)}>{submit}</button>
    </form>
  )
}
