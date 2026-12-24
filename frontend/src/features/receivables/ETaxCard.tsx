import { useState } from 'react'
import { api, ApiError, unwrap, type Schemas } from '../../api/client'
import { Details } from '../../components/Table'
import { ErrorNote, Field } from '../../components/ui'
import { digitsOnly } from '../../lib/decimal'
import { formatDateTime } from '../../lib/format'
import { useAction } from '../../lib/useSave'

const STATES: Record<Schemas['ETaxResult']['status'], [string, string]> = { SENT: ['กำลังส่ง', 'warn'], ISSUED: ['ออกใบกำกับแล้ว', 'ok'], FAILED: ['ไม่สำเร็จ', 'bad'] }

/** ผลการส่ง e-Tax ล่าสุด และช่องแก้เลขผู้เสียภาษีเพื่อส่งใหม่ */
export function ETaxCard({ billing: b }: { billing: Schemas['ARBilling'] }) {
  const [taxId, setTaxId] = useState(b.clientTaxId ?? '')
  const send = useAction(() => unwrap(api.POST('/api/v1/ar-billings/{id}/etax', { params: { path: { id: b.id } }, body: { clientTaxId: taxId } })))
  const e = b.etax
  if (!e && !b.canSendEtax) return null
  const fields = send.error instanceof ApiError ? send.error.fields : {}
  return (
    <section className="card">
      <h2>e-Tax Invoice</h2>
      {e && (
        <Details items={[
          ['ผลล่าสุด', <span className={`tag ${STATES[e.status][1]}`}>{STATES[e.status][0]}</span>], ['ครั้งที่ส่ง', e.attempt], ['เลขอ้างอิง', e.reference], ['รหัสข้อผิดพลาด', e.errorCode], ['รายละเอียด', e.errorMessage],
          ['ส่งเมื่อ', formatDateTime(e.submittedAt)], ['เลขผู้เสียภาษีของลูกค้า', b.clientTaxId],
        ]} />
      )}
      {e?.status === 'ISSUED' && (
        <div className="actions">
          <a className="button" href={`/api/v1/ar-billings/${b.id}/etax/pdf`} download>ดาวน์โหลด PDF</a>
          <a className="button" href={`/api/v1/ar-billings/${b.id}/etax/xml`} download>ดาวน์โหลด XML</a>
        </div>
      )}
      {b.canSendEtax && (
        <form className="stack" noValidate onSubmit={(ev) => { ev.preventDefault(); send.mutate(undefined) }}>
          <ErrorNote error={send.error} />
          <Field label="เลขประจำตัวผู้เสียภาษีของลูกค้า (13 หลัก)" error={fields.clientTaxId}><input inputMode="numeric" maxLength={13} value={taxId} onChange={(ev) => setTaxId(digitsOnly(ev.target.value))} /></Field>
          <div className="actions"><button type="submit" className="primary" disabled={send.isPending || taxId.length !== 13}>{e ? 'ส่ง e-Tax อีกครั้ง' : 'ส่ง e-Tax'}</button></div>
        </form>
      )}
    </section>
  )
}
