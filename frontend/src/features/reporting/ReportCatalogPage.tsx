import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap } from '../../api/client'
import { ErrorNote, Loading, PageHeader } from '../../components/ui'

export function ReportCatalogPage() {
  const { data, error } = useQuery({ queryKey: ['report-list'], queryFn: () => unwrap(api.GET('/api/v1/reports')) })
  if (error) return <ErrorNote error={error} />
  if (!data) return <Loading />
  return (
    <>
      <PageHeader title="รายงาน" detail="เลือกงวดบัญชี ดูบนจอ แล้วส่งออกเป็น Excel หรือ PDF" />
      <ul className="report-list">
        {data.map((r) => <li key={r.code}><Link className="card" to={`/reports/${r.code}`}><h2>{r.title}</h2><p>{r.description}</p></Link></li>)}
      </ul>
    </>
  )
}
