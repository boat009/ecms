import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { useState, type ReactNode } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, ApiError, unwrap, type Schemas } from '../../api/client'
import { ErrorNote, Loading, PageHeader } from '../../components/ui'
import { useRequisition } from './useRequisition'

export function RequisitionFormPage() {
  const { id } = useParams()
  const existing = useRequisition(id)
  if (existing.error) return <ErrorNote error={existing.error} />
  if (id && !existing.data) return <Loading />
  return <RequisitionForm key={id ?? 'new'} existing={existing.data} />
}

interface DraftLine {
  key: string
  itemId: string
  qty: string
}

const newLine = (): DraftLine => ({ key: crypto.randomUUID(), itemId: '', qty: '' })

function RequisitionForm({ existing }: { existing: Schemas['Requisition'] | undefined }) {
  const navigate = useNavigate()
  const client = useQueryClient()
  const [projectId, setProjectId] = useState(existing?.projectId ?? '')
  const [wbsId, setWbsId] = useState(existing?.wbsId ?? '')
  const [neededBy, setNeededBy] = useState(existing?.neededBy ?? '')
  const [purpose, setPurpose] = useState(existing?.purpose ?? '')
  const [lines, setLines] = useState<DraftLine[]>(() => existing?.lines.map((l) => ({ key: l.itemId, itemId: l.itemId, qty: l.qty })) ?? [newLine()])

  const projects = useQuery({ queryKey: ['projects'], queryFn: () => unwrap(api.GET('/api/v1/projects')) })
  const items = useQuery({ queryKey: ['items'], queryFn: () => unwrap(api.GET('/api/v1/items')) })
  const wbs = useQuery({
    queryKey: ['wbs', projectId],
    queryFn: () => unwrap(api.GET('/api/v1/projects/{id}/wbs', { params: { path: { id: projectId } } })),
    enabled: projectId !== '',
  })

  const body: Schemas['RequisitionInput'] = { projectId, wbsId, neededBy, purpose, lines: lines.map(({ itemId, qty }) => ({ itemId, qty })) }
  // key ผูกกับเนื้อหา กดซ้ำด้วยข้อมูลเดิมได้เอกสารเดิม แก้ข้อมูลแล้วส่งใหม่ถือเป็นคำขอใหม่
  const [attempt, setAttempt] = useState({ content: '', key: '' })
  const save = useMutation({
    mutationFn: (idempotencyKey: string) =>
      existing
        ? unwrap(api.PUT('/api/v1/purchase-requisitions/{id}', { params: { path: { id: existing.id } }, body: { ...body, version: existing.version } }))
        : unwrap(api.POST('/api/v1/purchase-requisitions', { params: { header: { 'Idempotency-Key': idempotencyKey } }, body })),
    onSuccess: async (saved) => {
      await client.invalidateQueries()
      void navigate(`/requisitions/${saved.id}`)
    },
  })
  const onSubmit = () => {
    const content = JSON.stringify(body)
    const next = attempt.content === content ? attempt : { content, key: crypto.randomUUID() }
    setAttempt(next)
    save.mutate(next.key)
  }

  const fields = save.error instanceof ApiError ? save.error.fields : {}
  const setLine = (key: string, change: Partial<DraftLine>) => setLines(lines.map((l) => (l.key === key ? { ...l, ...change } : l)))

  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${existing.docNo}` : 'สร้างใบขอซื้อ'} detail="ระบบคำนวณราคาจาก BOQ หรือราคาอ้างอิง แล้วเลือกเส้นทางอนุมัติให้เมื่อส่ง" />
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); onSubmit() }}>
        <ErrorNote error={projects.error ?? items.error ?? wbs.error ?? save.error} />
        <div className="grid">
          <Field label="โครงการ" error={fields.projectId}>
            <select value={projectId} onChange={(e) => { setProjectId(e.target.value); setWbsId('') }} required>
              <option value="">เลือกโครงการ</option>
              {projects.data?.map((p) => <option key={p.id} value={p.id}>{p.code} {p.name}</option>)}
            </select>
          </Field>
          <Field label="WBS" error={fields.wbsId}>
            <select value={wbsId} onChange={(e) => setWbsId(e.target.value)} disabled={!projectId} required>
              <option value="">{projectId ? 'เลือก WBS' : 'เลือกโครงการก่อน'}</option>
              {wbs.data?.map((w) => <option key={w.id} value={w.id}>{w.code} {w.name}</option>)}
            </select>
          </Field>
          <Field label="วันที่ต้องการใช้" error={fields.neededBy}>
            <input type="date" value={neededBy} onChange={(e) => setNeededBy(e.target.value)} required />
          </Field>
          <Field label="วัตถุประสงค์" error={fields.purpose}>
            <input value={purpose} onChange={(e) => setPurpose(e.target.value)} required />
          </Field>
        </div>

        <fieldset>
          <legend>รายการวัสดุ</legend>
          {lines.map((line, i) => {
            const item = items.data?.find((x) => x.id === line.itemId)
            return (
              <div className="line" key={line.key}>
                <Field label={`วัสดุ บรรทัดที่ ${i + 1}`} error={fields[`lines.${i}.itemId`]}>
                  <select value={line.itemId} onChange={(e) => setLine(line.key, { itemId: e.target.value })} required>
                    <option value="">เลือกวัสดุ</option>
                    {items.data?.map((x) => <option key={x.id} value={x.id}>{x.code} {x.name} {x.spec}</option>)}
                  </select>
                </Field>
                <Field label={item ? `จำนวน (${item.unit})` : 'จำนวน'} error={fields[`lines.${i}.qty`]}>
                  <input inputMode="decimal" value={line.qty} onChange={(e) => setLine(line.key, { qty: e.target.value.replace(/[^\d.]/g, '') })} required />
                </Field>
                <button type="button" onClick={() => setLines(lines.filter((l) => l.key !== line.key))} disabled={lines.length === 1} aria-label={`ลบบรรทัดที่ ${i + 1}`}>ลบ</button>
              </div>
            )
          })}
          <button type="button" onClick={() => setLines([...lines, newLine()])}>เพิ่มรายการ</button>
        </fieldset>

        <div className="actions">
          <button type="submit" className="primary" disabled={save.isPending || lines.some((l) => !l.itemId || !/^\d+(\.\d+)?$/.test(l.qty)) || !projectId || !wbsId}>บันทึกฉบับร่าง</button>
          <Link className="button" to={existing ? `/requisitions/${existing.id}` : '/requisitions'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}

const Field = ({ label, error, children }: { label: string; error: string | undefined; children: ReactNode }) => (
  <label className={error ? 'invalid' : ''}>
    {label}
    {children}
    {error && <span className="field-error">{error}</span>}
  </label>
)
