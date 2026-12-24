import { useQuery } from '@tanstack/react-query'
import { api, unwrap, type Schemas } from '../../api/client'
import { Table } from '../../components/Table'
import { ErrorNote, Loading, PageHeader } from '../../components/ui'
import { formatDateTime } from '../../lib/format'

const SYSTEMS: Record<Schemas['IntegrationSystem']['code'], [name: string, without: string]> = {
  ERP: ['ERP (ใบสำคัญบัญชี)', 'ฝ่ายบัญชีนำเข้าด้วยไฟล์ Excel แล้วยืนยันยอดเอง'],
  ETAX: ['ผู้ให้บริการ e-Tax Invoice', 'บิลที่อนุมัติแล้วไม่ถูกส่งออก e-Tax'],
  HR_WEBHOOK: ['HR แจ้งการเปลี่ยนแปลงทันที', 'ผู้ใช้ที่ลาออกไม่ถูกระงับโดยอัตโนมัติ'],
  HR_BATCH: ['HR ดึงรายชื่อรายวัน', 'พนักงานและอัตราค่าจ้างไม่ปรับตาม HR'],
}
const EVENTS: Record<Schemas['HREventView']['status'], [string, string]> = { RECEIVED: ['รับแล้ว', 'warn'], APPLIED: ['ปรับข้อมูลแล้ว', 'ok'], REJECTED: ['ไม่ผ่านการตรวจ', 'bad'] }

export function IntegrationsPage() {
  const { data, error } = useQuery({ queryKey: ['integrations'], queryFn: () => unwrap(api.GET('/api/v1/integrations')) })
  if (error) return <ErrorNote error={error} />
  if (!data) return <Loading />
  return (
    <>
      <PageHeader title="การเชื่อมต่อระบบภายนอก" detail="ที่อยู่และกุญแจของแต่ละระบบตั้งค่าบนเซิร์ฟเวอร์ หน้านี้ไม่แสดงข้อมูลค่าจ้าง" />
      <Table rows={data.systems} rowKey={(s) => s.code}
        columns={[
          { head: 'ระบบ', cell: (s) => <>{SYSTEMS[s.code][0]}{!s.connected && <div className="muted">{SYSTEMS[s.code][1]}</div>}</> },
          { head: 'สถานะ', cell: (s) => <span className={`tag ${s.connected ? 'ok' : 'warn'}`}>{s.connected ? 'ตั้งค่าแล้ว' : 'ยังไม่เชื่อมต่อ'}</span> },
        ]} />
      <section className="card">
        <h2>งานเบื้องหลังที่มีปัญหา</h2>
        {data.jobs.length === 0 && <p className="muted">ไม่มีงานที่ล้มเหลว</p>}
        {data.jobs.length > 0 && (
          <Table rows={data.jobs} rowKey={(j) => j.id}
            columns={[
              { head: 'งาน', cell: (j) => <code>{j.kind}</code> },
              { head: 'ลองแล้ว', num: true, cell: (j) => `${j.attempts} ครั้ง` },
              { head: 'สถานะ', cell: (j) => (j.status === 'DEAD' ? <span className="tag bad">หยุดแล้ว</span> : <><span className="tag warn">รอลองใหม่</span><div className="muted">{formatDateTime(j.nextRunAt)}</div></>) },
            ]} />
        )}
      </section>
      <section className="card">
        <h2>ข้อมูลล่าสุดจาก HR</h2>
        {data.events.length === 0 && <p className="muted">ยังไม่ได้รับข้อมูลจาก HR</p>}
        {data.events.length > 0 && (
          <Table rows={data.events} rowKey={(e) => e.id}
            columns={[
              { head: 'ได้รับเมื่อ', cell: (e) => formatDateTime(e.receivedAt) },
              { head: 'ช่องทาง', cell: (e) => (e.channel === 'WEBHOOK' ? 'แจ้งทันที' : 'รายวัน') },
              { head: 'รหัสพนักงาน', cell: (e) => e.employeeId ?? '-' },
              { head: 'ผล', cell: (e) => <><span className={`tag ${EVENTS[e.status][1]}`}>{EVENTS[e.status][0]}</span>{e.error && <div className="muted">{e.error}</div>}</> },
            ]} />
        )}
      </section>
    </>
  )
}
