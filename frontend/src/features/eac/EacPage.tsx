import { Link, useParams } from 'react-router'
import { api, unwrap } from '../../api/client'
import { Details, Table } from '../../components/Table'
import { ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { subtract } from '../../lib/decimal'
import { formatBaht, formatMonth } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { useEac } from './useEac'

const signed = (value: string) => <span className={value.startsWith('-') ? 'over' : ''}>{formatBaht(value)}</span>

export function EacPage() {
  const { id = '' } = useParams()
  const { data: e, error } = useEac(id)
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/eac-reviews/{id}/submit', { params: { path: { id } }, body: { version } })))
  if (error) return <ErrorNote error={error} />
  if (!e) return <Loading />
  const profit = e.contractValue === null ? null : subtract(e.contractValue, e.total, 2)
  return (
    <>
      <PageHeader title={`EAC ${e.projectCode} ${formatMonth(e.period)}`} detail={<>{e.docNo} <Status value={e.status} /></>}
        actions={e.canEdit && (
          <>
            <Link className="button" to="edit">{e.status === 'APPROVED' ? 'ทบทวนใหม่' : 'แก้ไข'}</Link>
            {e.status !== 'APPROVED' && <button type="button" className="primary" disabled={submit.isPending} onClick={() => submit.mutate(e.version)}>ส่งอนุมัติ</button>}
          </>
        )} />
      <ErrorNote error={submit.error} withFields />
      {profit?.startsWith('-') && <p className="note bad">EAC สูงกว่ามูลค่าสัญญา {formatBaht(profit.slice(1))} บาท ระบบจะเสนอตั้งสำรองขาดทุนเมื่อรับรู้รายได้ของงวดนี้</p>}
      <div className="stack">
        <section className="card">
          <Details items={[
            ['โครงการ', `${e.projectCode} ${e.projectName}`], ['มูลค่าสัญญารวม VO (บาท)', e.contractValue && formatBaht(e.contractValue)], ['EAC (บาท)', <b>{formatBaht(e.total)}</b>], ['กำไรที่คาด (บาท)', profit && signed(profit)],
            ['EAC เดือนก่อน (บาท)', e.previousTotal && formatBaht(e.previousTotal)], ['เปลี่ยนจากเดือนก่อน (บาท)', e.previousTotal && formatBaht(subtract(e.total, e.previousTotal, 2))], ['ผู้จัดทำ', e.createdBy], ['สรุปการทบทวน', e.note],
          ]} />
          <p className="muted">หน่วยเป็นบาท</p>
          <Table rows={e.lines} rowKey={(l) => l.wbsId}
            columns={[
              { head: 'WBS', cell: (l) => <div className="wide-name">{l.wbsCode} {l.wbsName}{l.note && <div className="muted">{l.note}</div>}</div> },
              { head: 'งบ', num: true, cell: (l) => formatBaht(l.control) },
              { head: 'ใช้ไปแล้ว', num: true, cell: (l) => formatBaht(l.actual) },
              { head: 'ต้องใช้อีก', num: true, cell: (l) => formatBaht(l.toComplete) },
              { head: 'EAC', num: true, cell: (l) => formatBaht(l.total) },
              { head: 'ต่างจากงบ', num: true, cell: (l) => signed(subtract(l.control, l.total, 2)) },
            ]}
            foot={<tr><th>รวม</th><td className="num">{formatBaht(e.control)}</td><td className="num">{formatBaht(e.actual)}</td><td className="num">{formatBaht(e.toComplete)}</td><td className="num">{formatBaht(e.total)}</td><td className="num">{signed(subtract(e.control, e.total, 2))}</td></tr>} />
        </section>
        {e.route && <ApprovalPanel key={e.route.id} route={e.route} />}
      </div>
    </>
  )
}
