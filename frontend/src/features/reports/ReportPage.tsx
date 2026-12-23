import { useQuery } from '@tanstack/react-query'
import { useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatDate, formatDateTime, formatQty } from '../../lib/format'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { SyncTags } from './SyncTags'

type Report = Schemas['DailyReport']

export function ReportPage() {
  const { id = '' } = useParams()
  const { data: report, error } = useQuery({ queryKey: ['daily-report', id], queryFn: () => unwrap(api.GET('/api/v1/daily-reports/{id}', { params: { path: { id } } })) })
  if (error) return <ErrorNote error={error} />
  if (!report) return <Loading />
  return (
    <>
      <PageHeader title={`รายงานประจำวันที่ ${formatDate(report.reportDate)}`} detail={<>{report.docNo} <Status value={report.status} /> <SyncTags {...report} /></>} />
      {report.canEdit && <p className="note warn">แก้ไข ถ่ายรูปเพิ่ม และส่งรายงานนี้ได้ในแอปมือถือ</p>}
      <div className="columns">
        <div className="stack">
          <section className="card">
            <dl>
              <div><dt>โครงการ</dt><dd>{report.projectCode} {report.projectName}</dd></div>
              <div><dt>ผู้รายงาน</dt><dd>{report.createdBy}</dd></div>
              <div><dt>สภาพอากาศ</dt><dd>{report.weather ?? '-'}</dd></div>
              <div><dt>แรงงาน</dt><dd>{report.manpower === null ? '-' : `${report.manpower} คน`}</dd></div>
              <div><dt>บันทึกบนเครื่อง</dt><dd>{report.deviceCapturedAt ? formatDateTime(report.deviceCapturedAt) : '-'}</dd></div>
              <div><dt>ขึ้นระบบ</dt><dd>{formatDateTime(report.serverSyncedAt)}</dd></div>
            </dl>
            {report.obstacles && <div><p className="muted">ปัญหาและอุปสรรค</p>{report.obstacles}</div>}
            {report.note && <div><p className="muted">บันทึก</p>{report.note}</div>}
          </section>
          <Entries report={report} />
        </div>
        {report.route && <ApprovalPanel key={report.route.id} route={report.route} />}
      </div>
      <Photos report={report} />
    </>
  )
}

function Entries({ report }: { report: Report }) {
  if (report.entries.length === 0) return null
  return (
    <section className="card">
      <h2>ความคืบหน้า</h2>
      <div className="table-wrap">
        <table>
          <thead><tr><th>งาน</th><th className="num">อนุมัติแล้ว</th><th className="num">รายงานนี้</th><th className="num">รูป</th></tr></thead>
          <tbody>
            {report.entries.map((e) => (
              <tr key={e.taskId}>
                <td>{e.name}<div className="muted">{e.wbsCode}</div>{e.reason && <div>เหตุผล: {e.reason}</div>}</td>
                <td className="num">{formatQty(e.previousPct)}%</td>
                <td className="num strong">{formatQty(e.newPct)}%{Number(e.newPct) < Number(e.previousPct) && <div className="over">ลดลง</div>}</td>
                <td className="num">{report.photos.filter((p) => p.taskId === e.taskId).length}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  )
}

function Photos({ report }: { report: Report }) {
  const names = new Map(report.entries.map((e) => [e.taskId, e.name]))
  return (
    <section className="card">
      <h2>รูปถ่าย {report.photos.length} รูป</h2>
      {report.photos.length === 0 && <p className="muted">รายงานนี้ไม่มีรูปถ่าย</p>}
      <div className="photos">
        {report.photos.map((p) => {
          const src = `/api/v1/daily-reports/${report.id}/photos/${p.id}`
          const task = (p.taskId && names.get(p.taskId)) || 'ภาพรวมหน้างาน'
          return (
            <figure key={p.id}>
              <a href={src} target="_blank" rel="noreferrer"><img src={src} alt={`${task} ถ่ายเมื่อ ${formatDateTime(p.deviceCapturedAt)}`} loading="lazy" /></a>
              <figcaption>
                {task}
                <div className="muted">{formatDateTime(p.deviceCapturedAt)}</div>
                {p.latitude !== null && p.longitude !== null && <div className="muted">พิกัด {p.latitude.toFixed(5)}, {p.longitude.toFixed(5)}</div>}
                <SyncTags {...p} />
              </figcaption>
            </figure>
          )
        })}
      </div>
    </section>
  )
}
