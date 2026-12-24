import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { Table } from '../../components/Table'
import { ErrorNote, Loading, PageHeader } from '../../components/ui'
import { formatDateTime, formatMonth } from '../../lib/format'
import { PeriodStatus } from './PeriodStatus'

export function PeriodListPage() {
  const list = useQuery({ queryKey: ['periods'], queryFn: () => unwrap(api.GET('/api/v1/accounting-periods')) })
  return (
    <>
      <PageHeader title="รับรู้รายได้และปิดงวด" detail="ปิดงวดตามลำดับเดือน เอกสารที่บันทึกหลังปิดงวดจะลงบัญชีในงวดปัจจุบัน" />
      <ErrorNote error={list.error} />
      {list.isPending && <Loading />}
      {list.data && (
        <Table rows={list.data} rowKey={(p) => p.period}
          columns={[
            { head: 'งวด', cell: (p) => <Link to={`/closing/${p.period}`}>{formatMonth(p.period)}</Link> },
            { head: 'รับรู้รายได้แล้ว', num: true, cell: (p) => (p.recognized ? `${p.recognized} โครงการ` : '-') },
            { head: 'สถานะ', cell: (p) => <PeriodStatus value={p.status} /> },
            { head: 'ปิดโดย', cell: (p) => p.closedBy && <>{p.closedBy}{p.closedAt && <div className="muted">{formatDateTime(p.closedAt)}</div>}</> },
          ]} />
      )}
    </>
  )
}
