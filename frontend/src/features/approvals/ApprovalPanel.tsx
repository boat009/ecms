import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useState } from 'react'
import { api, unwrap, type Schemas } from '../../api/client'
import { ErrorNote, Status } from '../../components/ui'
import { formatDateTime } from '../../lib/format'

type Decision = 'APPROVED' | 'RETURNED' | 'REJECTED'

const REASON = { PRIMARY: '', ALTERNATE: 'ผู้อนุมัติทดแทน', NEXT_LEVEL: 'ส่งขึ้นระดับถัดไป', SLA_ESCALATED: 'ส่งต่อเพราะเกินกำหนด' }

/** commentRequired ใช้กับเอกสารที่ต้องบันทึกเหตุผลแม้อนุมัติ เช่น ปลดล็อก 3-Way Match */
export function ApprovalPanel({ route, commentRequired = false }: { route: Schemas['ApprovalRoute']; commentRequired?: boolean }) {
  const steps = Map.groupBy(route.slots, (s) => s.step)
  return (
    <section className="card">
      <h2>เส้นทางอนุมัติ TOA #{route.toaCode}{route.round > 1 && ` · รอบที่ ${route.round}`}</h2>
      <ol className="route">
        {[...steps].map(([step, slots]) => (
          <li key={step} aria-current={route.status === 'PENDING' && step === route.currentStep ? 'step' : undefined}>
            {slots.map((s) => (
              <div key={s.role + s.approver}>
                <b>{s.approver}</b> <Status value={s.status} />
                <div className="muted">{[s.role, REASON[s.routeReason]].filter(Boolean).join(' · ')}</div>
                {s.decidedAt && <div className="muted">{s.decidedBy !== s.approver && `โดย ${s.decidedBy} แทน · `}{formatDateTime(s.decidedAt)}</div>}
                {s.comment && <blockquote>{s.comment}</blockquote>}
              </div>
            ))}
          </li>
        ))}
      </ol>
      {route.canDecide && <DecisionForm requestId={route.id} commentRequired={commentRequired} />}
    </section>
  )
}

function DecisionForm({ requestId, commentRequired }: { requestId: string; commentRequired: boolean }) {
  const client = useQueryClient()
  const [comment, setComment] = useState('')
  const decide = useMutation({
    mutationFn: (decision: Decision) =>
      unwrap(api.POST('/api/v1/approvals/{id}/decision', { params: { path: { id: requestId } }, body: { decision, comment } })),
    onSettled: () => client.invalidateQueries(),
  })
  const button = (decision: Decision, label: string, tone: string) => (
    <button type="button" className={tone} disabled={decide.isPending || ((commentRequired || decision !== 'APPROVED') && !comment.trim())} onClick={() => decide.mutate(decision)}>{label}</button>
  )
  return (
    <div className="decision">
      <label>
        ความเห็น
        <textarea rows={3} value={comment} onChange={(e) => setComment(e.target.value)} aria-describedby="comment-hint" />
      </label>
      <p id="comment-hint" className="muted">{commentRequired ? 'ต้องระบุเหตุผลทุกครั้ง' : 'ต้องระบุเหตุผลก่อนส่งกลับหรือไม่อนุมัติ'}</p>
      <ErrorNote error={decide.error} />
      <div className="actions">
        {button('APPROVED', 'อนุมัติ', 'primary')}
        {button('RETURNED', 'ส่งกลับแก้ไข', '')}
        {button('REJECTED', 'ไม่อนุมัติ', 'danger')}
      </div>
    </div>
  )
}
