import { Link, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { ErrorNote, Flags, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht, formatQty } from '../../lib/format'
import { usePaged } from '../../lib/usePaged'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { useBoq } from './useBoq'

export function BoqPage() {
  const { id = '' } = useParams()
  const { data: boq, error } = useBoq(id)
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/boqs/{id}/submit', { params: { path: { id } }, body: { version } })))
  if (error) return <ErrorNote error={error} />
  if (!boq) return <Loading />
  return (
    <>
      <PageHeader title={boq.docNo} detail={<><Status value={boq.status} /> <Flags tags={boq.route?.tags ?? []} /></>}
        actions={boq.canEdit && (
          <>
            <Link className="button" to="edit">แก้ไข</Link>
            <button type="button" className="primary" disabled={submit.isPending} onClick={() => submit.mutate(boq.version)}>ส่งอนุมัติ</button>
          </>
        )} />
      <ErrorNote error={submit.error} withFields />
      <div className="columns">
        <section className="card">
          <dl>
            <div><dt>โครงการ</dt><dd>{boq.projectCode} {boq.projectName}</dd></div>
            <div><dt>ผู้จัดทำ</dt><dd>{boq.createdBy}</dd></div>
            {boq.overPriceReason && <div><dt>เหตุผลที่งบสูงกว่าราคาเสนอขาย</dt><dd>{boq.overPriceReason}</dd></div>}
          </dl>
          <div className="table-wrap">
            <table>
              <thead><tr><th>WBS</th><th className="num">ราคาเสนอขาย (บาท)</th><th className="num">Control Budget (บาท)</th></tr></thead>
              <tbody>
                {boq.wbsTotals.map((t) => (
                  <tr key={t.wbsCode}><td>{t.wbsCode} {t.wbsName}</td><td className="num">{formatBaht(t.sellingAmount)}</td><td className="num">{formatBaht(t.controlAmount)}</td></tr>
                ))}
              </tbody>
              <tfoot><tr><th>รวม</th><td className="num">{formatBaht(boq.sellingTotal)}</td><td className="num">{formatBaht(boq.controlTotal)}</td></tr></tfoot>
            </table>
          </div>
        </section>
        {boq.route && <ApprovalPanel key={boq.route.id} route={boq.route} />}
      </div>
      <Lines lines={boq.lines} />
    </>
  )
}

function Lines({ lines }: { lines: Schemas['BOQLine'][] }) {
  const { visible, offset, pager } = usePaged(lines)
  return (
    <section className="card">
      <h2>รายการ {lines.length} บรรทัด</h2>
      {pager}
      <div className="table-wrap">
        <table>
          <thead><tr><th>ที่</th><th>WBS</th><th>รายการ</th><th className="num">ปริมาณ</th><th className="num">ราคาเสนอขาย</th><th className="num">Control Budget</th></tr></thead>
          <tbody>
            {visible.map((l, i) => (
              <tr key={offset + i}>
                <td>{offset + i + 1}</td>
                <td>{l.wbsCode}</td>
                <td>{l.description}{l.itemCode && <div className="muted">{l.itemCode}</div>}</td>
                <td className="num">{formatQty(l.qty)} {l.unit}</td>
                <td className="num">{formatBaht(l.sellingAmount)}</td>
                <td className={`num ${Number(l.controlAmount) > Number(l.sellingAmount) ? 'over' : ''}`}>{formatBaht(l.controlAmount)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </section>
  )
}
