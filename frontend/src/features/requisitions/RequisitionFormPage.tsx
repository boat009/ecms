import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { decimalOnly } from '../../lib/decimal'
import { formatQty } from '../../lib/format'
import { useStock } from '../../lib/useItems'
import { useSave } from '../../lib/useSave'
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
  const me = useMe()
  const navigate = useNavigate()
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

  const boq = useQuery({
    queryKey: ['boq-items', projectId],
    queryFn: () => unwrap(api.GET('/api/v1/projects/{id}/boq-items', { params: { path: { id: projectId } } })),
    enabled: projectId !== '',
  })

  const central = useStock(undefined, can(me, 'stock', 'READ'))

  const body: Schemas['RequisitionInput'] = { projectId, wbsId, neededBy, purpose, lines: lines.map(({ itemId, qty }) => ({ itemId, qty })) }
  const { save, isPending, error, fields } = useSave(
    (input: typeof body, key) =>
      existing
        ? unwrap(api.PUT('/api/v1/purchase-requisitions/{id}', { params: { path: { id: existing.id } }, body: { ...input, version: existing.version } }))
        : unwrap(api.POST('/api/v1/purchase-requisitions', { params: { header: { 'Idempotency-Key': key } }, body: input })),
    (saved) => void navigate(`/requisitions/${saved.id}`),
  )
  const setLine = (key: string, change: Partial<DraftLine>) => setLines(lines.map((l) => (l.key === key ? { ...l, ...change } : l)))

  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${existing.docNo}` : 'สร้างใบขอซื้อ'} detail="ระบบคำนวณราคาจาก BOQ หรือราคาอ้างอิง แล้วเลือกเส้นทางอนุมัติให้เมื่อส่ง" />
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save(body) }}>
        <ErrorNote error={projects.error ?? items.error ?? wbs.error ?? boq.error ?? error} />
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
            const left = boq.data?.find((b) => b.wbsId === wbsId && b.itemId === line.itemId)
            const inHQ = central.data?.find((s) => s.itemId === line.itemId)?.available
            return (
              <div className="line" key={line.key}>
                <Field label={`วัสดุ บรรทัดที่ ${i + 1}`} error={fields[`lines.${i}.itemId`]}>
                  <select value={line.itemId} onChange={(e) => setLine(line.key, { itemId: e.target.value })} required>
                    <option value="">เลือกวัสดุ</option>
                    {items.data?.map((x) => <option key={x.id} value={x.id}>{x.code} {x.name} {x.spec}</option>)}
                  </select>
                </Field>
                <Field label={item ? `จำนวน (${item.unit})` : 'จำนวน'} error={fields[`lines.${i}.qty`]}>
                  <input inputMode="decimal" value={line.qty} onChange={(e) => setLine(line.key, { qty: decimalOnly(e.target.value) })} required />
                </Field>
                <button type="button" onClick={() => setLines(lines.filter((l) => l.key !== line.key))} disabled={lines.length === 1} aria-label={`ลบบรรทัดที่ ${i + 1}`}>ลบ</button>
                {item && wbsId && !!boq.data?.length && (
                  <p className={`line-note ${left && Number(line.qty) <= Number(left.remainingQty) ? 'muted' : 'field-error'}`}>
                    {left
                      ? `ขอได้อีก ${formatQty(left.remainingQty)} จาก ${formatQty(left.boqQty)} ${item.unit} ตาม BOQ`
                      : 'ไม่มีวัสดุนี้ใน BOQ ของ WBS ที่เลือก'}
                  </p>
                )}
                {item && inHQ && Number(inHQ) > 0 && (
                  <p className="line-note">คลัง HQ มีของพร้อมจ่าย {formatQty(inHQ)} {item.unit} <Link to="/material-requisitions/new">เบิกจากคลังแทนการซื้อ</Link></p>
                )}
              </div>
            )
          })}
          <button type="button" onClick={() => setLines([...lines, newLine()])}>เพิ่มรายการ</button>
        </fieldset>

        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || lines.some((l) => !l.itemId || !/^\d+(\.\d+)?$/.test(l.qty)) || !projectId || !wbsId}>บันทึกฉบับร่าง</button>
          <Link className="button" to={existing ? `/requisitions/${existing.id}` : '/requisitions'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
