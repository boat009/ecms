import { useQuery } from '@tanstack/react-query'
import { Link, useParams } from 'react-router'
import { api, unwrap } from '../../api/client'
import { Details } from '../../components/Table'
import { ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht, formatMonth, formatQty } from '../../lib/format'
import { ApprovalPanel } from '../approvals/ApprovalPanel'

export function ProvisionPage() {
  const { id = '' } = useParams()
  const { data: p, error } = useQuery({ queryKey: ['provision', id], queryFn: () => unwrap(api.GET('/api/v1/onerous-provisions/{id}', { params: { path: { id } } })) })
  if (error) return <ErrorNote error={error} />
  if (!p) return <Loading />
  const reversal = p.adjustment.startsWith('-')
  return (
    <>
      <PageHeader title={p.docNo} detail={<>{reversal ? 'กลับรายการสำรองสัญญาขาดทุน' : 'ตั้งสำรองสัญญาขาดทุน'} <Status value={p.status} /></>} actions={<Link className="button" to={`/closing/${p.period}`}>ดูงวด {formatMonth(p.period)}</Link>} />
      <div className="columns">
        <section className="card">
          <Details items={[
            ['โครงการ', `${p.projectCode} ${p.projectName}`], ['มูลค่าสัญญารวม VO (บาท)', formatBaht(p.contractValue)], ['EAC (บาท)', formatBaht(p.eac)], ['POC', `${formatQty(p.pocPct)}%`],
            ['ขาดทุนที่คาดทั้งสัญญา (บาท)', formatBaht(p.expectedLoss)], ['ขาดทุนที่รับรู้แล้ว (บาท)', formatBaht(p.recognizedLoss)], ['สำรองที่ต้องมีหลังปรับ (บาท)', formatBaht(p.requiredBalance)],
            [reversal ? 'กลับรายการ (บาท)' : 'ตั้งเพิ่มงวดนี้ (บาท)', <b>{formatBaht(p.adjustment.replace('-', ''))}</b>], ['ผู้รันรับรู้รายได้', p.createdBy],
          ]} />
          <p className="muted">สำรองที่ต้องมี = ขาดทุนที่คาดทั้งสัญญา − ขาดทุนที่รับรู้แล้ว</p>
        </section>
        {p.route && <ApprovalPanel key={p.route.id} route={p.route} />}
      </div>
    </>
  )
}
