import { useState } from 'react'
import { api, unwrap, type Schemas } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { ErrorNote, Field, Loading, PageHeader, Status } from '../../components/ui'
import { useSave } from '../../lib/useSave'
import { useWbsCodes } from './useWbsCodes'

export function WbsPage() {
  const me = useMe()
  const list = useWbsCodes()
  const [editing, setEditing] = useState<Schemas['WBSCode'] | 'new'>()
  const canUpdate = can(me, 'wbs', 'UPDATE')
  return (
    <>
      <PageHeader title="รหัส WBS" detail="หมวดงานกลางที่ BOQ งบประมาณ และใบขอซื้อของทุกโครงการใช้ร่วมกัน"
        actions={can(me, 'wbs', 'CREATE') && !editing && <button type="button" className="primary" onClick={() => setEditing('new')}>เพิ่มรหัส</button>} />
      <ErrorNote error={list.error} />
      {editing && <WbsForm key={editing === 'new' ? 'new' : editing.id} existing={editing === 'new' ? undefined : editing} onDone={() => setEditing(undefined)} />}
      {list.isPending && <Loading />}
      {list.data && (
        <div className="table-wrap">
          <table>
            <thead><tr><th>รหัส</th><th>ชื่อ</th><th>สถานะ</th>{canUpdate && <th />}</tr></thead>
            <tbody>
              {list.data.map((w) => (
                <tr key={w.id}>
                  <td>{w.code}</td>
                  <td>{w.name}</td>
                  <td><Status value={w.isActive ? 'ACTIVE' : 'INACTIVE'} /></td>
                  {canUpdate && <td className="num"><button type="button" aria-label={`แก้ไข ${w.code}`} onClick={() => setEditing(w)}>แก้ไข</button></td>}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  )
}

function WbsForm({ existing, onDone }: { existing: Schemas['WBSCode'] | undefined; onDone: () => void }) {
  const [body, setBody] = useState<Schemas['WBSInput']>({ code: existing?.code ?? '', name: existing?.name ?? '', isActive: existing?.isActive ?? true })
  const { save, isPending, error, fields } = useSave(
    (input: typeof body, key) =>
      existing
        ? unwrap(api.PUT('/api/v1/wbs-codes/{id}', { params: { path: { id: existing.id } }, body: input }))
        : unwrap(api.POST('/api/v1/wbs-codes', { params: { header: { 'Idempotency-Key': key } }, body: input })),
    onDone,
  )
  return (
    <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); save(body) }}>
      <ErrorNote error={error} />
      <div className="grid">
        <Field label="รหัส" error={fields.code}><input value={body.code} onChange={(e) => setBody({ ...body, code: e.target.value })} disabled={!!existing} /></Field>
        <Field label="ชื่อ" error={fields.name}><input value={body.name} onChange={(e) => setBody({ ...body, name: e.target.value })} /></Field>
      </div>
      {existing && <label className="check"><input type="checkbox" checked={body.isActive} onChange={(e) => setBody({ ...body, isActive: e.target.checked })} /> เปิดให้ใช้ใน BOQ ใหม่</label>}
      <div className="actions">
        <button type="submit" className="primary" disabled={isPending}>บันทึก</button>
        <button type="button" onClick={onDone}>ยกเลิก</button>
      </div>
    </form>
  )
}
