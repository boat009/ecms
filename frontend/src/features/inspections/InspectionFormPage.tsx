import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { ProjectWbsFields } from '../../components/ProjectWbs'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { useSave } from '../../lib/useSave'
import { useBillable } from '../subcontracts/subcontractData'
import { INSPECTION_PURPOSES, useInspection } from './inspectionData'

export function InspectionFormPage() {
  const { id } = useParams()
  const existing = useInspection(id)
  if (existing.error) return <ErrorNote error={existing.error} />
  if (id && !existing.data) return <Loading />
  return <InspectionForm existing={existing.data} />
}

type Input = Schemas['InspectionInput']

function InspectionForm({ existing }: { existing: Schemas['Inspection'] | undefined }) {
  const navigate = useNavigate()
  const [purpose, setPurpose] = useState<Input['purpose']>(existing?.purpose === 'MATERIAL_SPEC' ? 'MATERIAL_SPEC' : 'SUBCON_WORK')
  const [contractId, setContractId] = useState(existing?.contractId ?? '')
  const [place, setPlace] = useState({ projectId: existing?.projectId ?? '', wbsId: existing?.wbsId ?? '' })
  const [description, setDescription] = useState(existing?.description ?? '')
  const [result, setResult] = useState<Input['result'] | ''>(existing?.result ?? '')
  const [note, setNote] = useState(existing?.note ?? '')
  const work = purpose === 'SUBCON_WORK'
  const contracts = useBillable(work)
  const contract = contracts.data?.find((c) => c.id === contractId)
  const { save, isPending, error, fields } = useSave(
    (body: Input, key) =>
      existing
        ? unwrap(api.PUT('/api/v1/inspections/{id}', { params: { path: { id: existing.id } }, body: { ...body, version: existing.version } }))
        : unwrap(api.POST('/api/v1/inspections', { params: { header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`/inspections/${saved.id}`),
  )
  const projectId = work ? (contract?.projectId ?? '') : place.projectId
  const ready = projectId && description.trim() && result && (work || place.wbsId) && (result === 'PASSED' || note.trim())
  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${existing.docNo}` : 'บันทึกผลตรวจ'} detail="PM อนุมัติผลก่อนจึงใช้เบิกงวดได้ รูปถ่ายเพิ่มได้จากแอปมือถือ" />
      <form className="card form" noValidate onSubmit={(e) => {
        e.preventDefault()
        if (result) save({ purpose, projectId, contractId: work ? contractId : null, wbsId: work ? null : place.wbsId, description, result, note })
      }}>
        <ErrorNote error={contracts.error ?? error} />
        <div className="grid">
          <Field label="ตรวจอะไร" error={fields.purpose}>
            <select value={purpose} disabled={!!existing} onChange={(e) => setPurpose(e.target.value as Input['purpose'])}>
              <option value="SUBCON_WORK">{INSPECTION_PURPOSES.SUBCON_WORK}</option>
              <option value="MATERIAL_SPEC">{INSPECTION_PURPOSES.MATERIAL_SPEC}</option>
            </select>
          </Field>
          {work ? (
            <Field label="สัญญาผู้รับเหมาช่วง" error={fields.contractId ?? fields.projectId}>
              <select value={contractId} onChange={(e) => setContractId(e.target.value)} required>
                <option value="">เลือกสัญญา</option>
                {contracts.data?.map((c) => <option key={c.id} value={c.id}>{c.docNo} {c.vendorName} ({c.projectCode})</option>)}
              </select>
            </Field>
          ) : <ProjectWbsFields value={place} onChange={setPlace} fields={fields} />}
        </div>
        <Field label="งานหรือวัสดุที่ตรวจ" error={fields.description}><input value={description} onChange={(e) => setDescription(e.target.value)} required /></Field>
        <Field label="ผลตรวจ" error={fields.result}>
          <select value={result} onChange={(e) => setResult(e.target.value as Input['result'] | '')} required>
            <option value="">เลือกผล</option>
            <option value="PASSED">ผ่าน</option>
            <option value="FAILED">ไม่ผ่าน เปิด NCR เมื่อ PM อนุมัติ</option>
          </select>
        </Field>
        <Field label={result === 'FAILED' ? 'สิ่งที่ต้องแก้ไข' : 'บันทึก (ถ้ามี)'} error={fields.note}><textarea rows={3} value={note} onChange={(e) => setNote(e.target.value)} required={result === 'FAILED'} /></Field>
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !ready}>บันทึกฉบับร่าง</button>
          <Link className="button" to={existing ? `/inspections/${existing.id}` : '/inspections'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
