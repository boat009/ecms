import { useState } from 'react'
import { Link, useParams } from 'react-router'
import { api, unwrap } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Details } from '../../components/Table'
import { ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatDate, formatDateTime } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { groupKey, useRoleName, useToaVersion } from './settingsData'
import { ToaTable } from './ToaTable'

export function ToaPage() {
  const { id = '' } = useParams()
  const editable = can(useMe(), 'settings', 'UPDATE')
  const roleName = useRoleName()
  const { data: v, error } = useToaVersion(id)
  const [all, setAll] = useState(false)
  const act = useAction(({ action, version }: { action: 'submit' | 'cancel'; version: number }) => unwrap(api.POST(`/api/v1/settings/toa-versions/{id}/${action}`, { params: { path: { id } }, body: { version } })))
  if (error) return <ErrorNote error={error} />
  if (!v) return <Loading />
  const compare = v.baseNo && !all
  return (
    <>
      <PageHeader title={v.docNo} detail={<>{v.name !== v.docNo && v.name} <Status value={v.status} /></>}
        actions={
          <>
            <Link className="button" to="/settings/toa">ตารางที่ใช้อยู่</Link>
            {editable && v.canEdit && (
              <>
                <button type="button" className="danger" disabled={act.isPending} onClick={() => act.mutate({ action: 'cancel', version: v.version })}>ยกเลิกฉบับนี้</button>
                <Link className="button" to="edit">แก้ไข</Link>
                <button type="button" className="primary" disabled={act.isPending || v.changed.length === 0} onClick={() => act.mutate({ action: 'submit', version: v.version })}>ส่งให้ MD อนุมัติ</button>
              </>
            )}
          </>
        } />
      <ErrorNote error={act.error} withFields />
      <div className={v.route ? 'columns' : ''}>
        <section className="card">
          <Details items={[
            ['เหตุผล', v.reason], ['ผู้จัดทำ', v.createdBy], ['จัดทำเมื่อ', formatDateTime(v.createdAt)], ['เทียบกับ', v.baseNo], ['ผู้อนุมัติ', v.approvedBy], ['ใช้ตั้งแต่', v.effectiveFrom && formatDate(v.effectiveFrom)],
          ]} />
          <p className="muted">เมื่ออนุมัติแล้ว เอกสารที่ส่งหลังจากนั้นใช้ตารางใหม่ เอกสารที่รออนุมัติอยู่ใช้เส้นทางเดิม</p>
        </section>
        {v.route && <ApprovalPanel key={v.route.id} route={v.route} />}
      </div>
      {v.baseNo && (
        <div className="segmented" role="group" aria-label="มุมมอง">
          <button type="button" aria-pressed={!all} onClick={() => setAll(false)}>เฉพาะที่เปลี่ยน ({v.changed.length})</button>
          <button type="button" aria-pressed={all} onClick={() => setAll(true)}>ทั้งตาราง</button>
        </div>
      )}
      {compare && v.changed.length === 0 && <p className="note">ยังเหมือนฉบับที่ใช้เทียบทุกรายการ</p>}
      {compare && v.changed.length > 0 && (
        <div className="compare wide">
          <section className="stack"><h2>เดิม</h2><ToaTable groups={v.baseGroups.filter((g) => v.changed.includes(groupKey(g)))} roleName={roleName} /></section>
          <section className="stack"><h2>ใหม่</h2><ToaTable groups={v.groups.filter((g) => v.changed.includes(groupKey(g)))} roleName={roleName} /></section>
        </div>
      )}
      {!compare && <ToaTable groups={v.groups} roleName={roleName} />}
    </>
  )
}
