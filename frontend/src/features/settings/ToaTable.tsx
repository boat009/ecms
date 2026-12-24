import { formatQty } from '../../lib/format'
import type { ToaGroup, ToaRole } from './settingsData'

const limit = (bands: ToaGroup['bands'], n: number) => {
  const over = bands[n - 1]?.upTo
  const upTo = bands[n]?.upTo
  if (over && upTo) return `เกิน ${formatQty(over)} ถึง ${formatQty(upTo)}`
  if (upTo) return `ไม่เกิน ${formatQty(upTo)}`
  return over ? `เกิน ${formatQty(over)}` : 'ทุกยอด'
}

/** ตารางอนุมัติ ลูกศรคั่นขั้น เครื่องหมายบวกคั่นผู้ที่อนุมัติพร้อมกัน */
export function ToaTable({ groups, roleName }: { groups: ToaGroup[]; roleName: (code: string) => string }) {
  const approver = (r: ToaRole) => roleName(r.role) + (r.destination ? ' (ปลายทาง)' : '')
  return (
    <div className="table-wrap">
      <table className="toa-table">
        <thead><tr><th>เอกสาร</th><th>รหัส</th><th>วงเงิน (บาท)</th><th>ผู้อนุมัติตามลำดับ</th></tr></thead>
        {groups.map((g) => (
          <tbody key={g.docType + g.variant} className="toa-group">
            {g.bands.map((b, n) => (
              <tr key={n}>
                {n === 0 && <th scope="rowgroup" rowSpan={g.bands.length}>{g.description}</th>}
                <td>{b.code}</td>
                <td className="nowrap">{limit(g.bands, n)}</td>
                <td><ol className="steps">{b.steps.map((s, i) => <li key={i}>{s.map(approver).join(' + ')}</li>)}</ol></td>
              </tr>
            ))}
          </tbody>
        ))}
      </table>
    </div>
  )
}
