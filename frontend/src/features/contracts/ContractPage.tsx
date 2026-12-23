import { Link, useParams } from 'react-router'
import { api, unwrap } from '../../api/client'
import { Empty, ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { formatBaht, formatDate, formatQty } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { ApprovalPanel } from '../approvals/ApprovalPanel'
import { GUARANTEE_KINDS, useContract } from './contractData'
import { ExpiryDate } from './ExpiryDate'

export function ContractPage() {
  const { id = '' } = useParams()
  const { data: contract, error } = useContract(id)
  const submit = useAction((version: number) => unwrap(api.POST('/api/v1/contracts/{id}/submit', { params: { path: { id } }, body: { version } })))
  if (error) return <ErrorNote error={error} />
  if (!contract) return <Loading />
  return (
    <>
      <PageHeader title={`สัญญา ${contract.contractNo}`} detail={<Status value={contract.status} />}
        actions={contract.canEdit && (
          <>
            <Link className="button" to="edit">แก้ไข</Link>
            <button type="button" className="primary" disabled={submit.isPending} onClick={() => submit.mutate(contract.version)}>ส่งอนุมัติ</button>
          </>
        )} />
      <ErrorNote error={submit.error} withFields />
      <div className="columns">
        <div className="stack">
          <section className="card">
            <dl>
              <div><dt>โครงการ</dt><dd>{contract.projectCode} {contract.projectName}</dd></div>
              <div><dt>ลูกค้า</dt><dd>{contract.clientName}{contract.clientTaxId && <div className="muted">{contract.clientTaxId}</div>}</dd></div>
              <div><dt>มูลค่าสัญญา (บาท ไม่รวม VAT)</dt><dd className="strong">{formatBaht(contract.originalValue)}</dd></div>
              <div><dt>VO ที่อนุมัติแล้ว (บาท)</dt><dd>{formatBaht(contract.approvedVoValue)}</dd></div>
              <div><dt>เงินล่วงหน้า</dt><dd>{formatQty(contract.advancePct)}%</dd></div>
              <div><dt>เงินประกันผลงาน</dt><dd>{formatQty(contract.retentionPct)}%</dd></div>
              <div><dt>วันส่งมอบ</dt><dd>{formatDate(contract.deliveryDate)}</dd></div>
              <div><dt>ผู้บันทึก</dt><dd>{contract.createdBy}</dd></div>
            </dl>
          </section>
          <section className="card">
            <h2>งวดชำระเงิน</h2>
            <div className="table-wrap">
              <table>
                <thead><tr><th>งวด</th><th>งานที่ต้องแล้วเสร็จ</th><th className="num">สัดส่วน</th><th>กำหนด</th></tr></thead>
                <tbody>
                  {contract.milestones.map((m, i) => (
                    <tr key={i}><td>{i + 1}</td><td>{m.description}</td><td className="num">{formatQty(m.pct)}%</td><td>{m.dueDate ? formatDate(m.dueDate) : '-'}</td></tr>
                  ))}
                </tbody>
              </table>
            </div>
          </section>
          <section className="card">
            <h2>หนังสือค้ำประกัน (LG)</h2>
            {contract.guarantees.length === 0 && <Empty>ไม่มีหนังสือค้ำประกัน</Empty>}
            {contract.guarantees.length > 0 && (
              <div className="table-wrap">
                <table>
                  <thead><tr><th>ประเภท</th><th>ธนาคารและเลขที่</th><th className="num">วงเงิน (บาท)</th><th>หมดอายุ</th></tr></thead>
                  <tbody>
                    {contract.guarantees.map((g, i) => (
                      <tr key={i}><td>{GUARANTEE_KINDS[g.kind]}</td><td>{g.bankName}<div className="muted">{g.referenceNo}</div></td><td className="num">{formatBaht(g.amount)}</td><td><ExpiryDate value={g.expiresOn} /></td></tr>
                    ))}
                  </tbody>
                </table>
              </div>
            )}
          </section>
        </div>
        {contract.route && <ApprovalPanel key={contract.route.id} route={contract.route} />}
      </div>
    </>
  )
}
