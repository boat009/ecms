import { Link, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { useMe } from '../../app/auth'
import { ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { dayNumber } from '../../lib/dates'
import { formatDate, formatQty } from '../../lib/format'
import { usePaged } from '../../lib/usePaged'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { useProjects } from '../projects/useProjects'
import { useBaseline } from './useSchedule'

type Baseline = Schemas['Baseline']

const daysApart = (from: string, to: string) => dayNumber(to) - dayNumber(from)

/** เช่น "ช้าลง 15 วัน" */
function shift(from: string, to: string): string {
  const days = daysApart(from, to)
  return days === 0 ? 'เท่าเดิม' : `${days > 0 ? 'ช้าลง' : 'เร็วขึ้น'} ${Math.abs(days)} วัน`
}

export function BaselinePage() {
  const { id = '' } = useParams()
  const me = useMe()
  const { data: plan, error } = useBaseline(id)
  const projects = useProjects()
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/schedule-baselines/{id}/submit', { params: { path: { id } }, body: { version } })))
  if (error) return <ErrorNote error={error} />
  if (!plan) return <Loading />
  const isPM = projects.data?.some((p) => p.id === plan.projectId && p.pmId === me.id && p.status !== 'CLOSED')
  return (
    <>
      <PageHeader title={plan.docNo} detail={<><Status value={plan.status} /> {plan.affectsDelivery && <span className="tag bad">กระทบวันส่งมอบ</span>}</>}
        actions={(
          <>
            {isPM && plan.status === 'ACTIVE' && <Link className="button" to={`/timeline/baselines/new?projectId=${plan.projectId}`}>ขอปรับแผน</Link>}
            {isPM && plan.status === 'REJECTED' && <Link className="button" to={`/timeline/baselines/new?from=${plan.id}`}>สร้างฉบับใหม่จากแผนนี้</Link>}
            {plan.canEdit && (
              <>
                <Link className="button" to="edit">แก้ไข</Link>
                <button type="button" className="primary" disabled={submit.isPending} onClick={() => submit.mutate(plan.version)}>ส่งอนุมัติ</button>
              </>
            )}
          </>
        )} />
      <ErrorNote error={submit.error} withFields />
      {plan.affectsDelivery && plan.plannedFinish && plan.deliveryDate && (
        <p className="note warn">แผนนี้จบช้ากว่าวันส่งมอบ {daysApart(plan.deliveryDate, plan.plannedFinish)} วัน จึงต้องให้ Senior PM และ MD อนุมัติ (TOA #15B)</p>
      )}
      <div className="columns">
        <section className="card">
          <dl>
            <div><dt>โครงการ</dt><dd>{plan.projectCode} {plan.projectName}</dd></div>
            <div><dt>ผู้จัดทำ</dt><dd>{plan.createdBy}</dd></div>
            <div><dt>ช่วงแผน</dt><dd>{plan.plannedStart && plan.plannedFinish && `${formatDate(plan.plannedStart)} ถึง ${formatDate(plan.plannedFinish)}`}</dd></div>
            <div><dt>วันส่งมอบ</dt><dd>{plan.deliveryDate ? formatDate(plan.deliveryDate) : 'ยังไม่กำหนด'}</dd></div>
            {plan.previousPlannedFinish && plan.plannedFinish && (
              <div><dt>วันจบเทียบแผนฉบับที่ {plan.previousRevision}</dt><dd>{shift(plan.previousPlannedFinish, plan.plannedFinish)} <span className="muted">จาก {formatDate(plan.previousPlannedFinish)}</span></dd></div>
            )}
          </dl>
          <div><p className="muted">เหตุผล</p>{plan.reason}</div>
          {plan.removedTasks.length > 0 && (
            <div><p className="muted">งานที่ถูกเอาออก</p><ul>{plan.removedTasks.map((t, i) => <li key={i}>{t.wbsCode} {t.name}</li>)}</ul></div>
          )}
        </section>
        {plan.route && <ApprovalPanel key={plan.route.id} route={plan.route} />}
      </div>
      <Tasks plan={plan} />
    </>
  )
}

function Tasks({ plan }: { plan: Baseline }) {
  const { visible, pager } = usePaged(plan.tasks)
  const moved = (now: string, before: string | null) => before !== null && before !== now
  const date = (now: string, before: string | null) => (
    <td className={moved(now, before) ? 'changed' : ''}>
      {formatDate(now)}
      {before !== null && moved(now, before) && <div className="muted">เดิม {formatDate(before)}<br />{shift(before, now)}</div>}
    </td>
  )
  return (
    <section className="card">
      <h2>งาน {plan.tasks.length} รายการ</h2>
      {plan.previousRevision !== null && <p className="muted">แถบสีคือวันที่ที่เปลี่ยนจากแผนฉบับที่ {plan.previousRevision}</p>}
      {pager}
      <div className="table-wrap">
        <table>
          <thead><tr><th>ที่</th><th>งาน</th><th>เริ่ม</th><th>เสร็จ</th><th>งานก่อนหน้า</th><th className="num">น้ำหนัก</th><th className="num">คืบหน้าจริง</th></tr></thead>
          <tbody>
            {visible.map((t) => (
              <tr key={t.id}>
                <td>{t.seq}</td>
                <td>
                  {t.name} {t.isCritical && <span className="tag">งานวิกฤต</span>} {plan.previousRevision !== null && t.previousStart === null && <span className="tag warn">งานใหม่</span>}
                  <div className="muted">{t.wbsCode}</div>
                </td>
                {date(t.plannedStart, t.previousStart)}
                {date(t.plannedFinish, t.previousFinish)}
                <td>{t.predecessors || '-'}</td>
                <td className="num">{formatQty(t.weightPct)}%</td>
                <td className="num">{formatQty(t.physicalPct)}%</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  )
}
