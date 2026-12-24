import { useState } from 'react'
import { Link } from 'react-router'
import { Details, Table } from '../../components/Table'
import { ErrorNote, Field, Loading, PageHeader } from '../../components/ui'
import { TIERS, useRoles } from './settingsData'

const RESOURCES: Record<string, string> = {
  project: 'โครงการ', contract: 'สัญญาลูกค้า', timeline: 'แผนงานและรายงานประจำวัน', boq: 'BOQ และ Control Budget', wbs: 'รหัส WBS', vo: 'งานเพิ่ม-ลด (VO)',
  site_pr: 'ใบขอซื้อหน้างาน', hq_pr: 'ใบขอซื้อเติมคลัง HQ', po: 'ใบสั่งซื้อ', vendor: 'คู่ค้า', subcon_contract: 'สัญญาผู้รับเหมาช่วง', subcon_ipc: 'งวดงานผู้รับเหมาช่วง', retention: 'เงินประกันผลงาน',
  inspection: 'ตรวจคุณภาพ', safety: 'ความปลอดภัย', timesheet: 'ลงเวลา',
  gr: 'ตรวจรับของ', stock: 'สต็อกและการเคลื่อนไหว', stock_valuation: 'มูลค่าสต็อก', equipment: 'อุปกรณ์หมุนเวียน', rental_rate: 'อัตราค่าเช่าอุปกรณ์', hq_budget: 'งบคลังกลาง', item: 'รหัสสินค้า',
  ap_payment: 'เจ้าหนี้และใบสั่งจ่าย', ar_billing: 'วางบิลลูกค้า', petty_cash: 'เงินสดย่อย', gl: 'ใบสำคัญบัญชีและไฟล์ธนาคาร', opening_balance: 'ยอดยกมา',
  budget_transfer: 'โอนงบ', eac: 'ประมาณการต้นทุน', closing: 'ปิดงวด', report: 'รายงาน', control_exception: 'รายการผิดปกติ', access_review: 'ทบทวนสิทธิ์', audit_log: 'Audit Log', sod: 'กฎแบ่งแยกหน้าที่', integration: 'การเชื่อมต่อภายนอก', settings: 'ตั้งค่าระบบ', delegation: 'มอบอำนาจ',
}

const ACTIONS = { READ: 'ดู', CREATE: 'สร้าง', UPDATE: 'แก้ไข', APPROVE: 'อนุมัติ', VOID: 'ยกเลิก (Void)' }

export function RolesPage() {
  const { data, error } = useRoles()
  const [wanted, setWanted] = useState('')
  if (error) return <ErrorNote error={error} />
  if (!data) return <Loading />
  const role = data.find((r) => r.code === wanted) ?? data[0]
  if (!role) return null
  const rows = Object.keys({ ...RESOURCES, ...role.permissions }).filter((r) => role.permissions[r])
  return (
    <>
      <PageHeader title="สิทธิ์ของแต่ละบทบาท" detail="กำหนดตาม RBAC ใน SRS การเปลี่ยนสิทธิ์ของบทบาทต้องผ่าน Change Request" actions={<Link className="button" to="/settings/users">ผู้ใช้ทั้งหมด</Link>} />
      <div className="filters">
        <Field label="บทบาท">
          <select value={role.code} onChange={(e) => setWanted(e.target.value)}>
            {Object.entries(TIERS).map(([tier, label]) => <optgroup key={tier} label={label}>{data.filter((r) => r.tier === tier).map((r) => <option key={r.code} value={r.code}>{r.name}</option>)}</optgroup>)}
          </select>
        </Field>
      </div>
      <section className="card">
        <Details items={[
          ['ระดับ', TIERS[role.tier]], ['ขอบเขตข้อมูล', role.allProjects ? 'ทุกโครงการ' : 'เฉพาะโครงการที่ได้รับมอบหมาย'], ['MFA', role.requiresMfa ? 'ต้องใช้' : 'ไม่บังคับ'],
          ['ราคาและต้นทุน', role.hidesCost ? 'มองไม่เห็น' : 'มองเห็น'], ['ผู้ถือบทบาท', `${role.users} คน`],
        ]} />
      </section>
      <Table rows={rows} rowKey={(r) => r} columns={[
        { head: 'เรื่อง', cell: (r) => RESOURCES[r] ?? r },
        ...Object.entries(ACTIONS).map(([action, label]) => ({ head: label, cell: (r: string) => (role.permissions[r]?.includes(action) ? <span className="tag ok">ได้</span> : <span className="muted">-</span>) })),
      ]} />
    </>
  )
}
