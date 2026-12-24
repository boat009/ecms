import { Link, useParams } from 'react-router'
import { api, unwrap } from '../../api/client'
import { Details, ItemCell, Table } from '../../components/Table'
import { ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { subtract } from '../../lib/decimal'
import { formatBaht, formatDate, formatQty } from '../../lib/format'
import { usePaged } from '../../lib/usePaged'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { SCOPES, useOpening } from './openingData'

export function OpeningPage() {
  const { id = '' } = useParams()
  const { data: o, error } = useOpening(id)
  const params = { path: { id } }
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/opening-balances/{id}/submit', { params, body: { version } })))
  const cancel = useAction((version: number) => unwrap(api.POST('/api/v1/opening-balances/{id}/cancel', { params, body: { version } })))
  const { visible, pager } = usePaged(o?.lines ?? [])
  if (error) return <ErrorNote error={error} />
  if (!o) return <Loading />
  const busy = submit.isPending || cancel.isPending
  const project = o.scope === 'PROJECT'
  const difference = subtract(o.importedTotal, o.trialBalance, 2)
  return (
    <>
      <PageHeader title={o.docNo} detail={<>{SCOPES[o.scope]} {o.targetCode} {o.targetName} <Status value={o.status} /></>}
        actions={o.canEdit && (
          <>
            <Link className="button" to="edit">แก้ไข</Link>
            <button type="button" className="danger" disabled={busy} onClick={() => cancel.mutate(o.version)}>ยกเลิกใบนี้</button>
            <button type="button" className="primary" disabled={busy || Number(difference) !== 0} onClick={() => submit.mutate(o.version)}>ส่งรับรองยอด</button>
          </>
        )} />
      <ErrorNote error={submit.error ?? cancel.error} withFields />
      {Number(difference) !== 0 && <p className="note bad">ยอดนำเข้าต่างจากงบทดลอง {formatBaht(difference)} บาท ต้องแก้ให้ตรงก่อนส่งรับรอง</p>}
      <div className="columns">
        <section className="card">
          <Details items={[
            ['ยอด ณ วันที่', formatDate(o.asOf)], ['ยอดนำเข้า (บาท)', <b>{formatBaht(o.importedTotal)}</b>], ['งบทดลอง (บาท)', formatBaht(o.trialBalance)], ['ผู้จัดทำ', o.createdBy],
            ['วางบิลงานสะสม (บาท)', project && formatBaht(o.cumulativeBilling)], ['เงินประกันที่ลูกค้าหักไว้ (บาท)', project && formatBaht(o.retentionHeld)], ['เงินล่วงหน้าที่ยังหักไม่หมด (บาท)', project && formatBaht(o.advanceBalance)], ['POC ที่รับรู้แล้ว', project && `${formatQty(o.previousPocPct)}%`],
          ]} />
          {pager}
          <Table rows={visible} rowKey={(l) => l.wbsCode + l.itemCode}
            columns={[
              !project && { head: 'สินค้า', cell: (l) => <ItemCell name={l.itemName} code={l.itemCode} /> },
              (project || o.lines.some((l) => l.wbsCode)) && { head: 'WBS', cell: (l) => `${l.wbsCode} ${l.wbsName}` },
              project && { head: 'ต้นทุนสะสม (บาท)', num: true, cell: (l) => formatBaht(l.cost) },
              project && { head: 'Committed ยกมา (บาท)', num: true, cell: (l) => formatBaht(l.committed) },
              !project && { head: 'จำนวน', num: true, cell: (l) => `${formatQty(l.qty)} ${l.unit}` },
              !project && { head: 'มูลค่า (บาท)', num: true, cell: (l) => formatBaht(l.value) },
            ]} />
        </section>
        {o.route && <ApprovalPanel key={o.route.id} route={o.route} />}
      </div>
    </>
  )
}
