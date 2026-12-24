import { useState } from 'react'
import { Link, useNavigate, useParams, useSearchParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { useMe } from '../../app/auth'
import { Empty, ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { decimalOnly } from '../../lib/decimal'
import { formatBaht, formatQty, todayInBangkok } from '../../lib/format'
import { useSave } from '../../lib/useSave'
import { useBillable } from '../subcontracts/subcontractData'
import { useIpc } from './ipcData'

export function IpcFormPage() {
  const { id } = useParams()
  const existing = useIpc(id)
  const billable = useBillable()
  if (existing.error ?? billable.error) return <ErrorNote error={existing.error ?? billable.error} />
  if (!billable.data || (id && !existing.data)) return <Loading />
  return <IpcForm existing={existing.data} contracts={billable.data} />
}

function IpcForm({ existing, contracts }: { existing: Schemas['IPC'] | undefined; contracts: Schemas['BillableSubcontract'][] }) {
  const me = useMe()
  const navigate = useNavigate()
  const [query] = useSearchParams()
  const [contractId, setContractId] = useState(existing?.contractId ?? query.get('contract') ?? '')
  const [inspectionId, setInspectionId] = useState(existing?.inspectionId ?? '')
  const [documentDate, setDocumentDate] = useState(existing?.documentDate ?? todayInBangkok())
  const [note, setNote] = useState(existing?.note ?? '')
  const [pct, setPct] = useState<Record<string, string>>(() => Object.fromEntries(existing?.lines.map((l) => [l.contractLineId, l.cumulativePct]) ?? []))
  const contract = contracts.find((c) => c.id === contractId)
  const lines = (contract?.lines ?? []).filter((l) => pct[l.id]).map((l) => ({ contractLineId: l.id, cumulativePct: pct[l.id] ?? '' }))
  const { save, isPending, error, fields } = useSave(
    (body: Schemas['IPCInput'], key) =>
      existing
        ? unwrap(api.PUT('/api/v1/ipcs/{id}', { params: { path: { id: existing.id } }, body: { ...body, version: existing.version } }))
        : unwrap(api.POST('/api/v1/ipcs', { params: { header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`/ipcs/${saved.id}`),
  )
  const inspections = [...(contract?.inspections ?? [])]
  if (existing?.inspectionId && !inspections.some((x) => x.id === existing.inspectionId)) {
    inspections.unshift({ id: existing.inspectionId, docNo: existing.inspectionDocNo ?? '', description: 'ที่แนบไว้เดิม', status: 'QC_PASSED' })
  }
  const blocked = !existing && contract?.openIpc
  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${existing.docNo}` : 'เบิกงวดงาน'} detail="กรอกผลงานสะสมถึงวันนี้ของแต่ละงาน ระบบคำนวณยอดงวดนี้และเงินหักให้" />
      {contracts.length === 0 && <Empty>ไม่มีสัญญาผู้รับเหมาช่วงที่เบิกงวดได้</Empty>}
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save({ contractId, inspectionId: inspectionId || null, documentDate, note, lines }) }}>
        <ErrorNote error={error} />
        <div className="grid">
          <Field label="สัญญา" error={fields.contractId}>
            <select value={contractId} disabled={!!existing} onChange={(e) => { setContractId(e.target.value); setInspectionId(''); setPct({}) }} required>
              <option value="">เลือกสัญญา</option>
              {contracts.map((c) => <option key={c.id} value={c.id}>{c.docNo} {c.vendorName} ({c.projectCode})</option>)}
            </select>
          </Field>
          <Field label="วันที่เอกสาร" error={fields.documentDate}><input type="date" max={todayInBangkok()} value={documentDate} onChange={(e) => setDocumentDate(e.target.value)} required /></Field>
          <Field label="ผลตรวจ QC" error={fields.inspectionId} {...(contract && inspections.length === 0 && { hint: 'ยังไม่มีผลตรวจที่ผ่านและยังไม่ถูกใช้ บันทึกร่างไว้ก่อนได้' })}>
            <select value={inspectionId} disabled={!contract} onChange={(e) => setInspectionId(e.target.value)}>
              <option value="">ยังไม่แนบ</option>
              {inspections.map((x) => <option key={x.id} value={x.id}>{x.docNo} {x.description}</option>)}
            </select>
          </Field>
        </div>
        {blocked && <p className="note warn">สัญญานี้มีใบเบิกงวดที่ยังไม่เสร็จอยู่แล้ว ต้องรอใบนั้นอนุมัติหรือยกเลิกก่อน</p>}
        {contract?.openNcr && <p className="note bad">สัญญานี้มี NCR ที่ยังไม่ปิด บันทึกร่างได้แต่ส่งอนุมัติไม่ได้</p>}
        {contract && (
          <fieldset className="wide-set">
            <legend>ผลงานสะสม</legend>
            {fields.lines && <p className="field-error">{fields.lines}</p>}
            <div className="table-wrap">
              <table className="edit-table">
                <thead><tr><th>งาน</th>{!me.hidesCost && <th className="num">มูลค่า (บาท)</th>}<th className="num">รับรองแล้ว</th><th className="num">สะสมถึงงวดนี้ (%)</th></tr></thead>
                <tbody>
                  {contract.lines.map((l) => {
                    const problem = fields[`lines.${lines.findIndex((x) => x.contractLineId === l.id)}.cumulativePct`]
                    return (
                      <tr key={l.id} className={problem ? 'invalid' : ''}>
                        <td>{l.description}<div className="muted">{l.wbsCode}</div>{problem && <div className="field-error">{problem}</div>}</td>
                        {!me.hidesCost && <td className="num">{l.amount && formatBaht(l.amount)}</td>}
                        <td className="num">{formatQty(l.certifiedPct)}%</td>
                        <td className="num"><input aria-label={`ผลงานสะสม ${l.description}`} inputMode="decimal" value={pct[l.id] ?? ''} onChange={(e) => setPct({ ...pct, [l.id]: decimalOnly(e.target.value) })} /></td>
                      </tr>
                    )
                  })}
                </tbody>
              </table>
            </div>
            <p className="muted">เว้นว่างไว้ถ้างานนั้นไม่มีผลงานเพิ่มในงวดนี้</p>
          </fieldset>
        )}
        <Field label="หมายเหตุ" error={fields.note}><textarea rows={2} value={note} onChange={(e) => setNote(e.target.value)} /></Field>
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !contract || blocked || lines.length === 0}>บันทึกฉบับร่าง</button>
          <Link className="button" to={existing ? `/ipcs/${existing.id}` : '/ipcs'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
