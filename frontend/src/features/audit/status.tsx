import { useQuery } from '@tanstack/react-query'
import { api, unwrap, type Schemas } from '../../api/client'

/** ถามซ้ำระหว่างรอ worker ตรวจ */
export const useAuditStatus = (enabled = true) =>
  useQuery({ queryKey: ['audit-status'], queryFn: () => unwrap(api.GET('/api/v1/audit-log/status')), enabled, refetchInterval: (q) => (q.state.data?.checking ? 2_000 : false) })

export function AuditProblem({ status: s }: { status: Schemas['AuditStatus'] }) {
  if (!s.problem) return null
  if (s.problem === 'COPY_FAILED') return <div className="note warn" role="alert">ส่งสำเนา Audit Log ไม่สำเร็จ ข้อมูลในระบบยังครบ ระบบจะลองใหม่เอง หากเกิน 1 วันให้ผู้ดูแลระบบตรวจที่เก็บสำเนา</div>
  return (
    <div className="note bad" role="alert">
      <b>{s.problem === 'CHAIN_BROKEN' ? 'Audit Log ถูกแก้ไขหรือหาย' : 'Audit Log ไม่ตรงกับสำเนาที่แก้ไม่ได้'}</b> พบครั้งแรกที่รายการ {s.brokenSeq} รายการตั้งแต่จุดนี้ใช้เป็นหลักฐานไม่ได้จนกว่าจะเทียบกับสำเนา WORM
    </div>
  )
}
