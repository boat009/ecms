import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Link, useParams } from 'react-router'
import { api, unwrap } from '../../api/client'
import { useMe } from '../../app/auth'
import { ErrorNote, Flags, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht, formatDate, formatQty } from '../../lib/format'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { useRequisition } from './useRequisition'

export function RequisitionPage() {
  const { id = '' } = useParams()
  const me = useMe()
  const client = useQueryClient()
  const { data: pr, error } = useRequisition(id)
  const submit = useMutation({
    mutationFn: (version: number) =>
      unwrap(api.POST('/api/v1/purchase-requisitions/{id}/submit', { params: { path: { id } }, body: { version } })),
    onSettled: () => client.invalidateQueries(),
  })
  if (error) return <ErrorNote error={error} />
  if (!pr) return <Loading />

  return (
    <>
      <PageHeader title={pr.docNo} detail={<><Status value={pr.status} /> <Flags tags={pr.route?.tags ?? []} /></>}
        actions={pr.canEdit && (
          <>
            <Link className="button" to="edit">แก้ไข</Link>
            <button type="button" className="primary" disabled={submit.isPending} onClick={() => submit.mutate(pr.version)}>ส่งอนุมัติ</button>
          </>
        )} />
      <ErrorNote error={submit.error} />
      <div className="columns">
        <section className="card">
          <dl>
            <div><dt>วัตถุประสงค์</dt><dd>{pr.purpose}</dd></div>
            <div><dt>โครงการ</dt><dd>{pr.projectCode}</dd></div>
            <div><dt>WBS</dt><dd>{pr.wbsCode} {pr.wbsName}</dd></div>
            <div><dt>ต้องการใช้</dt><dd>{formatDate(pr.neededBy)}</dd></div>
            <div><dt>ผู้ขอ</dt><dd>{pr.createdBy}</dd></div>
          </dl>
          <div className="table-wrap">
            <table>
              <thead>
                <tr><th>รายการ</th><th className="num">จำนวน</th>{!me.hidesCost && <><th className="num">ราคาต่อหน่วย</th><th className="num">รวม (บาท)</th></>}</tr>
              </thead>
              <tbody>
                {pr.lines.map((l) => (
                  <tr key={l.itemId}>
                    <td>{l.itemName}<div className="muted">{l.itemCode}</div></td>
                    <td className="num">{formatQty(l.qty)} {l.unit}</td>
                    {!me.hidesCost && <><td className="num">{l.unitPrice && formatBaht(l.unitPrice)}</td><td className="num">{l.amount && formatBaht(l.amount)}</td></>}
                  </tr>
                ))}
              </tbody>
              {pr.total && <tfoot><tr><th colSpan={3}>รวม ไม่รวม VAT</th><td className="num">{formatBaht(pr.total)}</td></tr></tfoot>}
            </table>
          </div>
        </section>
        {pr.route && <ApprovalPanel key={pr.route.id} route={pr.route} />}
      </div>
    </>
  )
}
