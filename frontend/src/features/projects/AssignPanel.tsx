import { api, unwrap, type Schemas } from '../../api/client'
import { ErrorNote, Loading } from '../../components/ui'
import { formatBaht } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { useLeads } from './useProjects'

/** เลือก PM โดยเห็นภาระงานของแต่ละคน (FR-1.1) */
export function AssignPanel({ project }: { project: Schemas['Project'] }) {
  const leads = useLeads()
  const assign = useAction((pmId: string) =>
    unwrap(api.PUT('/api/v1/projects/{id}/pm', { params: { path: { id: project.id } }, body: { pmId, version: project.version } })))
  return (
    <section className="card">
      <h2>{project.pmId ? 'เปลี่ยน PM' : 'มอบหมาย PM'}</h2>
      <p className="muted">PM ที่เลือกจะเห็นโครงการทันที{project.pmId && ' และรับเอกสารที่รอ PM คนเดิมอนุมัติไปด้วย'}</p>
      <ErrorNote error={leads.error ?? assign.error} withFields />
      {leads.isPending && <Loading />}
      {leads.data && (
        <div className="table-wrap">
          <table>
            <thead><tr><th>PM</th><th className="num">โครงการ</th><th className="num">มูลค่างานคงเหลือ (บาท)</th><th className="num">ล่าช้า</th><th /></tr></thead>
            <tbody>
              {leads.data.pms.map((l) => (
                <tr key={l.id}>
                  <td>{l.name}</td>
                  <td className="num">{l.projectCount}</td>
                  <td className="num">{formatBaht(l.remainingValue)}{l.unvaluedProjects > 0 && <div className="muted">ไม่รวม {l.unvaluedProjects} โครงการที่ยังไม่มีสัญญา</div>}</td>
                  <td className={`num ${l.delayedProjects > 0 ? 'over' : ''}`}>{l.delayedProjects}</td>
                  <td className="num">
                    {l.id === project.pmId
                      ? <span className="tag ok">PM ปัจจุบัน</span>
                      : <button type="button" disabled={assign.isPending} aria-label={`มอบหมายให้ ${l.name}`} onClick={() => assign.mutate(l.id)}>มอบหมาย</button>}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  )
}
