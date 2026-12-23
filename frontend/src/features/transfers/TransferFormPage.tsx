import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { ItemLines, useItemLines } from '../../components/ItemLines'
import { ProjectWbsFields } from '../../components/ProjectWbs'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { formatQty } from '../../lib/format'
import { useSiteStock } from '../../lib/useItems'
import { useSave } from '../../lib/useSave'
import { useTransfer } from './transferData'

export function TransferFormPage() {
  const { id } = useParams()
  const existing = useTransfer(id)
  if (existing.error) return <ErrorNote error={existing.error} />
  if (id && !existing.data) return <Loading />
  return <TransferForm existing={existing.data} />
}

function TransferForm({ existing }: { existing: Schemas['Transfer'] | undefined }) {
  const navigate = useNavigate()
  const [kind, setKind] = useState<Schemas['TransferInput']['kind']>(existing?.kind === 'SITE_TO_HQ' ? 'SITE_TO_HQ' : 'SITE_TO_SITE')
  const [from, setFrom] = useState({ projectId: existing?.fromProjectId ?? '', wbsId: existing?.fromWbsId ?? '' })
  const [to, setTo] = useState({ projectId: existing?.toProjectId ?? '', wbsId: existing?.toWbsId ?? '' })
  const [reason, setReason] = useState(existing?.reason ?? '')
  const lines = useItemLines(existing?.lines)
  const stock = useSiteStock(from.projectId, from.wbsId)
  const destinations = useQuery({ queryKey: ['destinations'], queryFn: () => unwrap(api.GET('/api/v1/transfers/destinations')), enabled: kind === 'SITE_TO_SITE' })
  const target = destinations.data?.find((d) => d.projectId === to.projectId)
  // ใบที่แก้อยู่จองของไว้เองไม่ได้ก่อนอนุมัติ จึงแสดงวัสดุเดิมแม้ของหมดไปแล้ว
  const options = [...stock.options, ...(existing?.lines ?? []).filter((l) => !stock.options.some((o) => o.id === l.itemId)).map((l) => ({ id: l.itemId, unit: l.unit, label: `${l.itemCode} ${l.itemName}` }))]
  const { save, isPending, error, fields } = useSave(
    (body: Schemas['TransferInput'], key) =>
      existing
        ? unwrap(api.PUT('/api/v1/transfers/{id}', { params: { path: { id: existing.id } }, body: { ...body, version: existing.version } }))
        : unwrap(api.POST('/api/v1/transfers', { params: { header: { 'Idempotency-Key': key } }, body })),
    (saved) => void navigate(`/transfers/${saved.id}`),
  )
  const toSite = kind === 'SITE_TO_SITE'
  return (
    <>
      <PageHeader title={existing ? `แก้ไข ${existing.docNo}` : 'สร้างใบโอน'} detail={toSite ? 'โอนวัสดุเหลือใช้ไปโครงการอื่น งบของทั้งสองโครงการปรับตามมูลค่าของ' : 'คืนวัสดุเหลือใช้เข้าคลัง HQ ต้องให้ QC ตรวจสภาพก่อนส่งอนุมัติ'} />
      <form className="card form" noValidate onSubmit={(e) => {
        e.preventDefault()
        save({ kind, fromProjectId: from.projectId, fromWbsId: from.wbsId, toProjectId: toSite ? to.projectId : null, toWbsId: toSite ? to.wbsId : null, reason, lines: lines.value })
      }}>
        <ErrorNote error={stock.error ?? destinations.error ?? error} />
        <div className="grid">
          <Field label="ประเภท" error={fields.kind}>
            <select value={kind} disabled={!!existing} onChange={(e) => setKind(e.target.value as typeof kind)}>
              <option value="SITE_TO_SITE">โอนไปโครงการอื่น</option>
              <option value="SITE_TO_HQ">คืนคลัง HQ</option>
            </select>
          </Field>
          <Field label="เหตุผล" error={fields.reason}><input value={reason} onChange={(e) => setReason(e.target.value)} required /></Field>
          <ProjectWbsFields prefix="ต้นทาง: " value={from} onChange={setFrom} fields={fields} names={{ projectId: 'fromProjectId', wbsId: 'fromWbsId' }} />
          {toSite && (
            <>
              <Field label="ปลายทาง: โครงการ" error={fields.toProjectId}>
                <select value={to.projectId} onChange={(e) => setTo({ projectId: e.target.value, wbsId: '' })} required>
                  <option value="">เลือกโครงการ</option>
                  {destinations.data?.filter((d) => d.projectId !== from.projectId).map((d) => <option key={d.projectId} value={d.projectId}>{d.projectCode} {d.projectName}</option>)}
                </select>
              </Field>
              <Field label="ปลายทาง: WBS" error={fields.toWbsId}>
                <select value={to.wbsId} disabled={!target} onChange={(e) => setTo({ ...to, wbsId: e.target.value })} required>
                  <option value="">{target ? 'เลือก WBS' : 'เลือกโครงการก่อน'}</option>
                  {target?.wbs.map((w) => <option key={w.id} value={w.id}>{w.code} {w.name}</option>)}
                </select>
              </Field>
            </>
          )}
        </div>
        {stock.empty && <p className="note warn">WBS นี้ไม่มีของพร้อมโอนในคลังไซต์</p>}
        <ItemLines state={lines} options={options} fields={fields} note={(itemId, qty) => {
          const row = stock.rows.find((s) => s.itemId === itemId)
          return row?.available && <p className={`line-note ${Number(qty) > Number(row.available) ? 'field-error' : 'muted'}`}>พร้อมโอน {formatQty(row.available)} {row.unit}</p>
        }} />
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !lines.complete || !from.wbsId || !reason.trim() || (toSite && !to.wbsId)}>บันทึกฉบับร่าง</button>
          <Link className="button" to={existing ? `/transfers/${existing.id}` : '/transfers'}>ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
