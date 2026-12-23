import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { Empty, ErrorNote, Flags, Loading, PageHeader } from '../../components/ui'
import { docPath } from '../../lib/docs'
import { formatBaht, formatDateTime } from '../../lib/format'

export function ApprovalsPage() {
  const inbox = useQuery({ queryKey: ['approvals'], queryFn: () => unwrap(api.GET('/api/v1/approvals')) })
  return (
    <>
      <PageHeader title="รออนุมัติ" detail="เรียงจากเอกสารที่รอนานที่สุด" />
      <ErrorNote error={inbox.error} />
      {inbox.isPending && <Loading />}
      {inbox.data?.length === 0 && <Empty>ไม่มีเอกสารรอคุณอนุมัติ</Empty>}
      {!!inbox.data?.length && (
        <div className="table-wrap">
          <table>
            <thead>
              <tr><th>เอกสาร</th><th>โครงการ</th><th>ผู้ขอ</th><th className="num">ยอด (บาท)</th><th>TOA</th><th>รอตั้งแต่</th></tr>
            </thead>
            <tbody>
              {inbox.data.map((i) => (
                <tr key={i.id}>
                  <td>
                    <Link to={docPath(i.docType, i.docId)}>{i.docNo}</Link> <Flags tags={i.tags} />
                    <div className="muted">{i.title}{i.onBehalfOf && ` · อนุมัติแทน ${i.onBehalfOf}`}</div>
                  </td>
                  <td>{i.project ?? 'สำนักงานใหญ่'}</td>
                  <td>{i.requester}</td>
                  <td className="num">{Number(i.amount) === 0 ? '-' : formatBaht(i.amount)}</td>
                  <td>#{i.toaCode}</td>
                  <td>{formatDateTime(i.waitingFrom)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  )
}
