import { Link, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { rawFile } from '../../components/FileImport'
import { Details } from '../../components/Table'
import { ErrorNote, Field, Flags, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht, formatDate, formatDateTime } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { CATEGORIES, useVoucher, VOUCHER_KINDS } from './pettyCashData'

export function VoucherPage() {
  const { id = '' } = useParams()
  const { data: v, error } = useVoucher(id)
  const params = { path: { id } }
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/petty-cash/vouchers/{id}/submit', { params, body: { version } })))
  const cancel = useAction((version: number) => unwrap(api.POST('/api/v1/petty-cash/vouchers/{id}/cancel', { params, body: { version } })))
  if (error) return <ErrorNote error={error} />
  if (!v) return <Loading />
  const busy = submit.isPending || cancel.isPending
  const expense = v.kind === 'EXPENSE'
  const needsPhoto = expense && v.photos.length === 0
  return (
    <>
      <PageHeader title={v.docNo} detail={<>{VOUCHER_KINDS[v.kind]} <Status value={v.status} /> <Flags tags={v.route?.tags ?? []} /></>}
        actions={v.canEdit && (
          <>
            <Link className="button" to="edit">แก้ไข</Link>
            <button type="button" className="danger" disabled={busy} onClick={() => cancel.mutate(v.version)}>ยกเลิกใบนี้</button>
            <button type="button" className="primary" disabled={busy || needsPhoto} onClick={() => submit.mutate(v.version)}>ส่งอนุมัติ</button>
          </>
        )} />
      <ErrorNote error={submit.error ?? cancel.error} withFields />
      {v.splitFlagged && <p className="note warn">รวมกับใบอื่นที่จ่ายให้ร้านเดียวกันในวันเดียวกันแล้วเกินวงเงินของ PM จึงส่งอนุมัติตามยอดรวม</p>}
      <div className="columns">
        <div className="stack">
          <section className="card">
            <Details items={[
              ['โครงการ', `${v.projectCode} ${v.projectName}`], ['WBS', v.wbsCode && `${v.wbsCode} ${v.wbsName ?? ''}`], ['จำนวนเงิน (บาท)', <b>{formatBaht(v.amount)}</b>], ['จ่ายให้', expense && v.payee], ['ประเภท', expense && CATEGORIES[v.category]],
              [expense ? 'วันที่ในใบเสร็จ' : 'วันที่เบิก', formatDate(v.documentDate)], ['วันที่ลงบัญชี', v.postingDate && formatDate(v.postingDate)], ['ผู้ถือเงิน', v.createdBy], ['หมายเหตุ', v.note],
            ]} />
          </section>
          {expense && <Receipts voucher={v} />}
        </div>
        {v.route && <ApprovalPanel key={v.route.id} route={v.route} />}
      </div>
    </>
  )
}

function Receipts({ voucher: v }: { voucher: Schemas['PettyCashVoucher'] }) {
  const path = (photoId: string) => ({ params: { path: { id: v.id, photoId } } })
  const upload = useAction((file: File) => unwrap(api.PUT('/api/v1/petty-cash/vouchers/{id}/photos/{photoId}', { ...path(crypto.randomUUID()), ...rawFile(file) })))
  const remove = useAction((photoId: string) => unwrap(api.DELETE('/api/v1/petty-cash/vouchers/{id}/photos/{photoId}', path(photoId))))
  return (
    <section className="card">
      <h2>รูปใบเสร็จ {v.photos.length} รูป</h2>
      {v.canEdit && (
        <Field label="เพิ่มรูปใบเสร็จ" hint="JPEG หรือ PNG ไม่เกิน 5 MB ต้องมีอย่างน้อย 1 รูปก่อนส่งอนุมัติ">
          <input type="file" accept="image/jpeg,image/png" disabled={upload.isPending} onChange={(e) => { const file = e.target.files?.[0]; if (file) upload.mutate(file); e.target.value = '' }} />
        </Field>
      )}
      {upload.isPending && <p role="status" className="muted">กำลังส่งรูป</p>}
      <ErrorNote error={upload.error ?? remove.error} />
      {v.photos.length > 0 && (
        <div className="photos">
          {v.photos.map((p, i) => {
            const src = `/api/v1/petty-cash/vouchers/${v.id}/photos/${p.id}`
            return (
              <figure key={p.id}>
                <a href={src} target="_blank" rel="noreferrer"><img src={src} alt={`ใบเสร็จรูปที่ ${i + 1}`} loading="lazy" /></a>
                <figcaption className="muted">ส่งเมื่อ {formatDateTime(p.uploadedAt)}</figcaption>
                {v.canEdit && <button type="button" disabled={remove.isPending} onClick={() => remove.mutate(p.id)} aria-label={`ลบใบเสร็จรูปที่ ${i + 1}`}>ลบรูป</button>}
              </figure>
            )
          })}
        </div>
      )}
    </section>
  )
}
