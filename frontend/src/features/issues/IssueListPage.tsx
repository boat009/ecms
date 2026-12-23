import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { isSiteStaff, useMe } from '../../app/auth'
import { Table } from '../../components/Table'
import { Empty, ErrorNote, Loading, PageHeader } from '../../components/ui'
import { formatBaht, formatDate, formatQty } from '../../lib/format'

export function IssueListPage() {
  const me = useMe()
  const list = useQuery({ queryKey: ['issues'], queryFn: () => unwrap(api.GET('/api/v1/material-issues')) })
  return (
    <>
      <PageHeader title="เบิกใช้หน้างาน" detail="บันทึกวัสดุที่นำไปติดตั้ง ต้นทุนย้ายจาก Uninstalled เป็น Actual ทันที"
        actions={isSiteStaff(me) && <Link className="button primary" to="/material-issues/new">บันทึกเบิกใช้</Link>} />
      <ErrorNote error={list.error} />
      {list.isPending && <Loading />}
      {list.data?.length === 0 && <Empty>ยังไม่มีการเบิกใช้</Empty>}
      {!!list.data?.length && (
        <Table rows={list.data} rowKey={(x) => x.id}
          columns={[
            { head: 'เลขที่', cell: (x) => <>{x.docNo}<div className="muted">{formatDate(x.documentDate)}</div></> },
            { head: 'โครงการ', cell: (x) => <>{x.projectCode}<div className="muted">{x.wbsCode} {x.wbsName}</div></> },
            { head: 'รายการ', cell: (x) => x.lines.map((l) => <div key={l.itemCode}>{l.itemName} {formatQty(l.qty)} {l.unit}</div>) },
            { head: 'จ่ายให้', cell: (x) => <>{x.issuedTo}<div className="muted">โดย {x.issuedBy}</div></> },
            !me.hidesCost && { head: 'มูลค่า (บาท)', num: true, cell: (x) => x.value && formatBaht(x.value) },
          ]} />
      )}
    </>
  )
}
