import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { Table } from '../../components/Table'
import { Empty, ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { docPath } from '../../lib/docs'
import { formatBaht, formatDateTime } from '../../lib/format'
import { useAction } from '../../lib/useSave'

type Exception = Schemas['ControlException']

const TYPES: Record<Exception['type'], [label: string, detail: (d: Record<string, string>) => string]> = {
  SUBSTITUTE_RECEIVER: ['รับของแทนผู้รับปกติ', (d) => d.reason ?? ''],
  ANTI_SPLIT: ['สงสัยแบ่งซื้อแบ่งจ่าย', (d) => `ใบนี้ ${formatBaht(d.amount ?? '0')} บาท รวมใบที่เกี่ยวข้อง ${formatBaht(d.routed_amount ?? '0')} บาท`],
  FREIGHT_OVER_BUDGET: ['ค่าขนส่งทำให้ WBS เกินงบ', (d) => `เกินงบ ${formatBaht(d.over ?? '0')} บาท`],
}

export function ExceptionListPage() {
  const { data, error } = useQuery({ queryKey: ['control-exceptions'], queryFn: () => unwrap(api.GET('/api/v1/control-exceptions')) })
  const [all, setAll] = useState(false)
  const [reviewing, setReviewing] = useState<string>()
  if (error) return <ErrorNote error={error} />
  if (!data) return <Loading />
  const rows = data.filter((x) => all || !x.reviewedAt)
  const open = data.filter((x) => !x.reviewedAt).length
  const target = data.find((x) => x.id === reviewing)
  return (
    <>
      <PageHeader title="รายการผิดปกติของการควบคุม" detail={`รอตรวจ ${open} รายการ ทบทวนทุกเดือนตาม SOD-02`} />
      {target && <ReviewForm key={target.id} item={target} onClose={() => setReviewing(undefined)} />}
      <div className="toolbar">
        <div className="segmented">
          <button type="button" aria-pressed={!all} onClick={() => setAll(false)}>รอตรวจ</button>
          <button type="button" aria-pressed={all} onClick={() => setAll(true)}>ทั้งหมด</button>
        </div>
      </div>
      {rows.length === 0 && <Empty>{all ? 'ยังไม่มีรายการผิดปกติ' : 'ตรวจครบทุกรายการแล้ว'}</Empty>}
      {rows.length > 0 && (
        <Table rows={rows} rowKey={(x) => x.id}
          columns={[
            { head: 'เรื่อง', cell: (x) => <div className="wide-name"><b>{TYPES[x.type][0]}</b><div className="muted">{TYPES[x.type][1](x.detail)}</div></div> },
            { head: 'เอกสาร', cell: (x) => <><Link to={docPath(x.docNo.startsWith('EQ-') ? 'EQUIPMENT_REQUEST' : x.docType, x.docId)}>{x.docNo || 'เปิดเอกสาร'}</Link><div className="muted">{x.projectCode ?? 'คลัง HQ'}</div></> },
            { head: 'เกิดเมื่อ', cell: (x) => <>{formatDateTime(x.raisedAt)}<div className="muted">{x.raisedBy}</div></> },
            { head: 'ผลการตรวจ', cell: (x) => (x.reviewedAt ? <><span className="tag ok">ตรวจแล้ว</span><div className="muted">{x.reviewNote} โดย {x.reviewedBy}</div></> : x.canReview ? <button type="button" onClick={() => setReviewing(x.id)}>บันทึกผลตรวจ</button> : <span className="tag warn">รอผู้รับผิดชอบตรวจ</span>) },
          ]} />
      )}
    </>
  )
}

function ReviewForm({ item: x, onClose }: { item: Exception; onClose: () => void }) {
  const [note, setNote] = useState('')
  const review = useAction(() => unwrap(api.POST('/api/v1/control-exceptions/{id}/review', { params: { path: { id: x.id } }, body: { note } })))
  return (
    <form className="card" onSubmit={(e) => { e.preventDefault(); review.mutate(undefined, { onSuccess: onClose }) }}>
      <h2>ผลการตรวจ {x.docNo}</h2>
      <p>{TYPES[x.type][0]} {TYPES[x.type][1](x.detail)}</p>
      <ErrorNote error={review.error} withFields />
      <Field label="สิ่งที่ตรวจและข้อสรุป"><textarea rows={2} value={note} onChange={(e) => setNote(e.target.value)} autoFocus /></Field>
      <div className="actions">
        <button type="submit" className="primary" disabled={review.isPending || !note.trim()}>บันทึกผลตรวจ</button>
        <button type="button" onClick={onClose}>ยังไม่บันทึก</button>
      </div>
    </form>
  )
}
