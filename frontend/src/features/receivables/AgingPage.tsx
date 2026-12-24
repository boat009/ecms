import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { Table } from '../../components/Table'
import { Empty, ErrorNote, Loading, PageHeader } from '../../components/ui'
import { sum } from '../../lib/decimal'
import { formatBaht, formatDate, formatQty } from '../../lib/format'
import { AGING_BUCKETS } from './billingData'

export function AgingPage() {
  const { data: report, error } = useQuery({ queryKey: ['ar-aging'], queryFn: () => unwrap(api.GET('/api/v1/ar-aging')) })
  if (error) return <ErrorNote error={error} />
  if (!report) return <Loading />
  return (
    <>
      <PageHeader title="อายุลูกหนี้" detail={`ยอดค้างรับ ณ ${formatDate(report.asOf)} ค่าเผื่อคำนวณตามอัตราผลขาดทุนด้านเครดิต (ECL) ของแต่ละช่วงอายุ`} />
      <Table rows={report.buckets} rowKey={(b) => b.bucket}
        columns={[
          { head: 'ช่วงอายุ', cell: (b) => AGING_BUCKETS[b.bucket] },
          { head: 'ค้างรับ (บาท)', num: true, cell: (b) => formatBaht(b.exposure) },
          { head: 'อัตรา ECL', num: true, cell: (b) => `${formatQty(b.lossRate)}%` },
          { head: 'ค่าเผื่อ (บาท)', num: true, cell: (b) => formatBaht(b.provision) },
        ]}
        foot={<tr><th>รวม</th><td className="num">{formatBaht(sum(report.buckets.map((b) => b.exposure), 2))}</td><td /><td className="num">{formatBaht(sum(report.buckets.map((b) => b.provision), 2))}</td></tr>} />
      {report.rows.length === 0 && <Empty>ไม่มีลูกหนี้ค้างรับ</Empty>}
      {report.rows.length > 0 && (
        <Table rows={report.rows} rowKey={(r) => r.billingId}
          columns={[
            { head: 'ใบวางบิล', cell: (r) => <Link to={`/billings/${r.billingId}`}>{r.docNo}</Link> },
            { head: 'ลูกค้า', cell: (r) => <>{r.clientName}<div className="muted">{r.projectCode}</div></> },
            { head: 'ครบกำหนด', cell: (r) => formatDate(r.dueDate) },
            { head: 'เกินกำหนด', num: true, cell: (r) => (r.daysOverdue > 0 ? <span className="over">{r.daysOverdue} วัน</span> : '-') },
            { head: 'ค้างรับ (บาท)', num: true, cell: (r) => formatBaht(r.outstanding) },
          ]} />
      )}
    </>
  )
}
