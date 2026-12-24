import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { Details, Register } from '../../components/Table'
import { Status } from '../../components/ui'
import { formatBaht, formatDate } from '../../lib/format'
import { CATEGORIES, useFunds } from './pettyCashData'

export function VoucherListPage() {
  const funds = useFunds()
  const list = useQuery({ queryKey: ['petty-cash-vouchers'], queryFn: () => unwrap(api.GET('/api/v1/petty-cash/vouchers')) })
  const mine = funds.data?.filter((f) => f.isCustodian) ?? []
  return (
    <Register title="เงินสดย่อย" detail="ผู้ถือเงินของโครงการบันทึกค่าใช้จ่ายพร้อมรูปใบเสร็จ ต้นทุนลง WBS เมื่ออนุมัติ"
      actions={
        <>
          <Link className="button" to="/petty-cash/funds">วงเงินและการตรวจนับ</Link>
          {mine.length > 0 && <Link className="button" to="/petty-cash/new?kind=REPLENISHMENT">เบิกชดเชย</Link>}
          {mine.length > 0 && <Link className="button primary" to="/petty-cash/new">บันทึกค่าใช้จ่าย</Link>}
        </>
      }
      list={list} text={(v) => `${v.docNo} ${v.projectCode} ${v.payee} ${v.wbsCode ?? ''} ${CATEGORIES[v.category] ?? ''}`} empty="ยังไม่มีรายการเงินสดย่อย"
      columns={[
        { head: 'เลขที่', cell: (v) => <><Link to={`/petty-cash/${v.id}`}>{v.docNo}</Link><div className="muted">{formatDate(v.documentDate)}</div></> },
        { head: 'โครงการ', cell: (v) => <>{v.projectCode}<div className="muted">{v.wbsCode}</div></> },
        { head: 'จ่ายให้', cell: (v) => <>{v.payee}<div className="muted">{v.kind === 'EXPENSE' && CATEGORIES[v.category]}</div></> },
        { head: 'ยอด (บาท)', num: true, cell: (v) => formatBaht(v.amount) },
        { head: 'สถานะ', cell: (v) => <><Status value={v.status} /> {v.splitFlagged && <span className="tag bad">อาจซอยบิล</span>}</> },
      ]}>
      {mine.map((f) => (
        <section className="card" key={f.id}>
          <h2>เงินสดของคุณ {f.projectCode} {f.projectName}</h2>
          <Details items={[['เงินสดที่ควรมีในมือ (บาท)', <b>{formatBaht(f.cash)}</b>], ['วงเงิน (บาท)', formatBaht(f.limit)], ['รออนุมัติ (บาท)', formatBaht(f.pending)]]} />
        </section>
      ))}
    </Register>
  )
}
