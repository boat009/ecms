import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Table } from '../../components/Table'
import { ErrorNote, PageHeader } from '../../components/ui'
import { formatDate } from '../../lib/format'

/** SRS 4.2 */
const RULES = [
  ['SOD-00', 'สร้างเอกสารใด ๆ ในระบบ', 'อนุมัติเอกสารฉบับนั้น', 'ถ้าชนกัน ระบบส่งไปผู้อนุมัติแทนระดับเดียวกันก่อน แล้วจึงขึ้นระดับถัดไป'],
  ['SOD-01', 'สร้างใบขอซื้อหรือใบเบิก', 'อนุมัติใบขอซื้อหรือใบเบิก', 'ผู้สร้างไม่ถูกเลือกเป็นผู้อนุมัติ'],
  ['SOD-02', 'สร้างใบขอซื้อหรือใบเบิก', 'ตรวจรับของ', 'ไซต์เล็กให้ QC รับแทน รองลงมาคือ PM คลัง HQ ให้ผู้จัดการคลังรับแทน และบันทึกเป็นรายการผิดปกติทุกครั้ง'],
  ['SOD-03', 'สร้าง แก้ไข หรืออนุมัติบัญชีคู่ค้า', 'ออกใบสั่งซื้อ ทำหรืออนุมัติใบสั่งจ่าย', 'ฝ่ายจัดซื้อและ MD แก้ไขหรืออนุมัติบัญชีคู่ค้าไม่ได้'],
  ['SOD-04', 'สร้างใบสั่งซื้อหรือสัญญาผู้รับเหมาช่วง', 'อนุมัติเอกสารเดียวกัน', 'ผู้สร้างไม่ถูกเลือกเป็นผู้อนุมัติ'],
  ['SOD-05', 'บันทึกความคืบหน้าหน้างาน', 'อนุมัติความคืบหน้า', 'ผู้บันทึกไม่ถูกเลือกเป็นผู้อนุมัติ'],
  ['SOD-06', 'จัดทำใบสั่งจ่าย', 'อนุมัติจ่ายเงิน', 'ผู้จัดทำไม่ถูกเลือกเป็นผู้อนุมัติ'],
  ['SOD-07', 'ตรวจรับของ', 'บันทึกใบแจ้งหนี้ของใบรับนั้น', 'ระบบไม่ให้ผู้รับของบันทึกใบแจ้งหนี้'],
  ['SOD-08', 'สร้างงวดงานผู้รับเหมาช่วง (IPC)', 'รับรองหรืออนุมัติงวดงาน', 'ผู้สร้างไม่ถูกเลือกเป็นผู้รับรอง'],
  ['SOD-09', 'ส่งออกไฟล์ธนาคาร หรืออนุมัติบัญชีคู่ค้า', 'อนุมัติโอนในระบบธนาคาร', 'ผู้ถือ Token ของธนาคารส่งออกไฟล์หรืออนุมัติบัญชีคู่ค้าไม่ได้'],
  ['SOD-10', 'ผู้ดูแลระบบ (IT)', 'บทบาททางธุรกิจใด ๆ', 'ระบบไม่ให้ถือสองบทบาทนี้พร้อมกัน'],
  ['SOD-11', 'จัดทำประมาณการต้นทุน (EAC)', 'อนุมัติ EAC รายเดือน', 'ผู้ควบคุมต้นทุนอาวุโสจัดทำ ผู้จัดการควบคุมต้นทุนและผู้จัดการบัญชีอนุมัติ'],
  ['SOD-12', 'ดูแลคลังสินค้า', 'อนุมัติตัดของสูญหายของคลังนั้น', 'ผู้จัดการคลังและสโตร์อนุมัติของคลังตนเองไม่ได้'],
] as const

export function SodPage() {
  const me = useMe()
  const counts = useQuery({ queryKey: ['sod-counts'], queryFn: () => unwrap(api.GET('/api/v1/sod-counts')) })
  const count = (rule: string) => counts.data?.find((c) => c.rule === rule)
  return (
    <>
      <PageHeader title="กฎแบ่งแยกหน้าที่ (SoD)" detail="ระบบบังคับใช้ทุกข้อขณะทำรายการ จำนวนครั้งนับ 90 วันล่าสุด"
        actions={can(me, 'audit_log', 'READ') && <Link className="button" to="/audit-log?action=DENIED">ดูคำขอที่ถูกปฏิเสธ</Link>} />
      <ErrorNote error={counts.error} />
      <Table rows={[...RULES]} rowKey={(r) => r[0]} columns={[
        { head: 'รหัส', cell: (r) => <b className="nowrap">{r[0]}</b> },
        { head: 'ผู้ที่ทำสิ่งนี้', cell: (r) => r[1] },
        { head: 'ห้ามทำสิ่งนี้', cell: (r) => r[2] },
        { head: 'ระบบบังคับอย่างไร', cell: (r) => r[3] },
        { head: 'ปฏิเสธ', num: true, cell: (r) => counts.data && (count(r[0])?.denied ?? 0) },
        { head: 'ยกเว้น', num: true, cell: (r) => {
          const n = count(r[0])?.exceptions ?? 0
          if (!counts.data) return null
          return n > 0 && can(me, 'control_exception', 'READ') ? <Link to="/control-exceptions">{n}</Link> : n
        } },
        { head: 'ครั้งล่าสุด', cell: (r) => { const at = count(r[0])?.lastAt; return at ? <span className="nowrap">{formatDate(at)}</span> : '-' } },
      ]} />
      <p className="muted">กฎที่ผู้สร้างห้ามอนุมัติเองมักไม่มีครั้งที่ปฏิเสธ เพราะระบบตัดผู้สร้างออกตั้งแต่เลือกผู้อนุมัติ</p>
    </>
  )
}
