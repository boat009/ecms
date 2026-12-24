import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { api, unwrap } from '../../api/client'
import { hasRole, useMe } from '../../app/auth'
import { Table } from '../../components/Table'
import { Empty, ErrorNote, Loading, PageHeader } from '../../components/ui'
import { sum } from '../../lib/decimal'
import { formatBaht, formatDate, formatDateTime } from '../../lib/format'
import { useSave } from '../../lib/useSave'

export function BankExportListPage() {
  const me = useMe()
  const navigate = useNavigate()
  const [picked, setPicked] = useState<string[]>([])
  const payments = useQuery({ queryKey: ['ap-payments'], queryFn: () => unwrap(api.GET('/api/v1/ap-payments')) })
  const exports = useQuery({ queryKey: ['bank-exports'], queryFn: () => unwrap(api.GET('/api/v1/bank-exports')) })
  const { save, isPending, error } = useSave(
    (paymentIds: string[], key) => unwrap(api.POST('/api/v1/bank-exports', { params: { header: { 'Idempotency-Key': key } }, body: { paymentIds } })),
    (saved) => navigate(`/bank-exports/${saved.id}`),
  )
  const waiting = (payments.data ?? []).filter((p) => p.status === 'APPROVED')
  const chosen = waiting.filter((p) => picked.includes(p.id))
  const mayExport = hasRole(me, 'SENIOR_ACCOUNTANT', 'ACCOUNTING_MANAGER')
  const all = chosen.length === waiting.length
  return (
    <>
      <PageHeader title="ส่งไฟล์ธนาคาร" detail="รวมใบสั่งจ่ายที่อนุมัติครบเป็นไฟล์โอนเงิน ใบที่ส่งออกแล้วถูกล็อกและส่งออกซ้ำไม่ได้" />
      <ErrorNote error={payments.error ?? exports.error} />
      {(payments.isPending || exports.isPending) && <Loading />}
      {payments.data && (
        <section className="card">
          <h2>รอส่งออก</h2>
          {waiting.length === 0 && <p className="muted">ไม่มีใบสั่งจ่ายที่รอส่งออก</p>}
          {waiting.length > 0 && (
            <>
              <ErrorNote error={error} />
              <Table rows={waiting} rowKey={(p) => p.id}
                columns={[
                  mayExport && { head: 'เลือก', cell: (p) => <input type="checkbox" className="pick" aria-label={`เลือก ${p.docNo}`} checked={picked.includes(p.id)} onChange={(e) => setPicked(e.target.checked ? [...picked, p.id] : picked.filter((x) => x !== p.id))} /> },
                  { head: 'ใบสั่งจ่าย', cell: (p) => <Link to={`/payments/${p.id}`}>{p.docNo}</Link> },
                  { head: 'คู่ค้า', cell: (p) => p.vendorName },
                  { head: 'วันที่จ่าย', cell: (p) => formatDate(p.payOn) },
                  { head: 'ยอดจ่าย (บาท)', num: true, cell: (p) => formatBaht(p.amount) },
                ]} />
              {mayExport && (
                <div className="actions">
                  <button type="button" className="primary" disabled={isPending || chosen.length === 0} onClick={() => save(chosen.map((p) => p.id))}>
                    {chosen.length === 0 ? 'เลือกใบสั่งจ่ายที่จะส่งออก' : `ส่งออก ${chosen.length} ใบ รวม ${formatBaht(sum(chosen.map((p) => p.amount), 2))} บาท`}
                  </button>
                  <button type="button" onClick={() => setPicked(all ? [] : waiting.map((p) => p.id))}>{all ? 'ไม่เลือกทั้งหมด' : 'เลือกทั้งหมด'}</button>
                </div>
              )}
            </>
          )}
        </section>
      )}
      {exports.data && <h2>ไฟล์ที่ส่งออกแล้ว</h2>}
      {exports.data?.length === 0 && <Empty>ยังไม่เคยส่งออกไฟล์</Empty>}
      {!!exports.data?.length && (
        <Table rows={exports.data} rowKey={(x) => x.id}
          columns={[
            { head: 'เลขที่', cell: (x) => <Link to={`/bank-exports/${x.id}`}>{x.docNo}</Link> },
            { head: 'ส่งออกเมื่อ', cell: (x) => <>{formatDateTime(x.exportedAt)}<div className="muted">{x.exportedBy}</div></> },
            { head: 'ยอดรวม (บาท)', num: true, cell: (x) => formatBaht(x.total) },
            { head: 'ธนาคารโอนแล้ว', cell: (x) => <span className={`tag ${x.paid === x.payments ? 'ok' : 'warn'}`}>{x.paid} จาก {x.payments} ใบ</span> },
          ]} />
      )}
    </>
  )
}
