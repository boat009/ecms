import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { api, unwrap, type Schemas } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { Table } from '../../components/Table'
import { ErrorNote, Loading, PageHeader } from '../../components/ui'
import { useAction } from '../../lib/useSave'

type Account = Schemas['GLAccount']

export function AccountsPage() {
  const me = useMe()
  const { data, error } = useQuery({ queryKey: ['gl-accounts'], queryFn: () => unwrap(api.GET('/api/v1/gl/accounts')) })
  const [edits, setEdits] = useState<Record<string, Schemas['GLAccountInput']>>({})
  const save = useAction((body: Schemas['GLAccountInput'][]) => unwrap(api.PUT('/api/v1/gl/accounts', { body })))
  if (error) return <ErrorNote error={error} />
  if (!data) return <Loading />
  const editable = can(me, 'gl', 'UPDATE')
  const changed = Object.values(edits)
  const cell = (a: Account, leg: 'debit' | 'credit') => {
    const current = edits[a.event] ?? { event: a.event, debit: a.debit ?? '', credit: a.credit ?? '' }
    const name = leg === 'debit' ? a.debitText : a.creditText
    if (!editable) return a[leg] ?? <span className="tag warn">ยังไม่กำหนด</span>
    return <input aria-label={`รหัสบัญชี ${name} ของ ${a.event}`} className={current[leg] ? '' : 'changed'} maxLength={40} value={current[leg]} onChange={(e) => setEdits({ ...edits, [a.event]: { ...current, [leg]: e.target.value } })} />
  }
  return (
    <>
      <PageHeader title="ผังบัญชีของ ECMS" detail="กำหนดรหัสบัญชีของ ERP ให้แต่ละเหตุการณ์ มีผลกับใบสำคัญบัญชีที่ยังไม่จัดชุด"
        actions={editable && <button type="button" className="primary" disabled={save.isPending || changed.length === 0} onClick={() => save.mutate(changed, { onSuccess: () => setEdits({}) })}>{changed.length > 0 ? `บันทึก ${changed.length} เหตุการณ์` : 'บันทึก'}</button>} />
      <ErrorNote error={save.error} withFields />
      {save.isSuccess && changed.length === 0 && <p className="note" role="status">บันทึกแล้ว</p>}
      <div className="edit-table">
        <Table rows={data} rowKey={(a) => a.event}
          columns={[
            { head: 'เหตุการณ์', cell: (a) => <code>{a.event}</code> },
            { head: 'เดบิต', cell: (a) => a.debitText },
            { head: 'รหัสเดบิต', cell: (a) => cell(a, 'debit') },
            { head: 'เครดิต', cell: (a) => a.creditText },
            { head: 'รหัสเครดิต', cell: (a) => cell(a, 'credit') },
          ]} />
      </div>
    </>
  )
}
