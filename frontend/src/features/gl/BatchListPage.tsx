import { useQuery } from '@tanstack/react-query'
import { Link, useNavigate } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Table } from '../../components/Table'
import { Empty, ErrorNote, Loading, PageHeader } from '../../components/ui'
import { formatBaht, formatDateTime } from '../../lib/format'
import { useSave } from '../../lib/useSave'
import { BatchStatus, ControlTotal } from './BatchStatus'

export function BatchListPage() {
  const me = useMe()
  const navigate = useNavigate()
  const { data, error, isPending } = useQuery({ queryKey: ['gl-batches'], queryFn: () => unwrap(api.GET('/api/v1/gl/batches')) })
  // ใส่เวลาเพื่อให้การกดแต่ละครั้งเป็นคำขอใหม่ แม้ไม่มีข้อมูลอื่นให้กรอก
  const run = useSave((_: number, key) => unwrap(api.POST('/api/v1/gl/batches', { params: { header: { 'Idempotency-Key': key } }, body: {} })), (b) => navigate(`/gl/${b.id}`))
  return (
    <>
      <PageHeader title="ใบสำคัญบัญชี (JV) และ ERP" detail="ระบบสร้างใบสำคัญบัญชีจากเอกสารที่ลงบัญชีแล้ว และจัดชุดส่งทุกวันเวลา 23:00 น."
        actions={
          <>
            <Link className="button" to="/gl/accounts">ผังบัญชี</Link>
            {can(me, 'gl', 'CREATE') && <button type="button" className="primary" disabled={run.isPending} onClick={() => run.save(Date.now())}>{run.isPending ? 'กำลังจัดชุด' : 'จัดชุดตอนนี้'}</button>}
          </>
        } />
      <ErrorNote error={error ?? run.error} />
      {isPending && <Loading />}
      {data && !data.connected && <p className="note warn">ยังไม่ได้เชื่อมต่อ ERP ให้ดาวน์โหลดแต่ละชุดเป็น Excel ไปนำเข้าเอง แล้วกลับมายืนยันยอด</p>}
      {!!data?.unmapped && <p className="note warn">มี {data.unmapped} เหตุการณ์ที่ยังไม่กำหนดรหัสบัญชี{data.waiting > 0 && ` และใบสำคัญบัญชีค้างอยู่ ${data.waiting} ใบ`} <Link to="/gl/accounts">กำหนดรหัสบัญชี</Link></p>}
      {data?.batches.length === 0 && <Empty>ยังไม่มีชุดใบสำคัญบัญชี</Empty>}
      {!!data?.batches.length && (
        <Table rows={data.batches} rowKey={(b) => b.id}
          columns={[
            { head: 'ชุด', cell: (b) => <><Link to={`/gl/${b.id}`}>{b.docNo}</Link><div className="muted">{b.vouchers} ใบ</div></> },
            { head: 'จัดชุดเมื่อ', cell: (b) => <>{formatDateTime(b.createdAt)}<div className="muted">{b.triggeredBy}</div></> },
            { head: 'ยอดใน ECMS (บาท)', num: true, cell: (b) => formatBaht(b.debit) },
            { head: 'ยอดใน ERP (บาท)', num: true, cell: (b) => (b.erpDebit === null ? '-' : formatBaht(b.erpDebit)) },
            { head: 'กระทบยอด', cell: (b) => <ControlTotal batch={b} /> },
            { head: 'สถานะ', cell: (b) => <><BatchStatus batch={b} />{b.status === 'READY' && b.tries > 0 && <div className="muted">ลองแล้ว {b.tries} จาก 5 ครั้ง</div>}</> },
          ]} />
      )}
    </>
  )
}
