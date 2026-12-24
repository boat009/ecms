import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { Status, type StatusCode } from '../../components/ui'
import { docLabel, docPath } from '../../lib/docs'
import { formatDate } from '../../lib/format'

export type MyDocument = Schemas['MyDocument']

export const useMyDocuments = () => useQuery({ queryKey: ['my-documents'], queryFn: () => unwrap(api.GET('/api/v1/my-documents')) })

/** สถานะมาจากเอกสารหลายชนิด ทุกค่ามีชื่อใน STATUS */
export const DocumentStatus = ({ doc }: { doc: MyDocument }) => <Status value={doc.status as StatusCode} />

/** บอกว่าเอกสารอยู่ที่ใคร หรือเหตุผลที่ถูกส่งกลับ */
export function whereabouts(d: MyDocument): string {
  if (d.note) return `ส่งกลับ: ${d.note}`
  if (d.waitingOn.length > 0) return `รอ ${d.waitingOn.join(', ')}${d.since ? ` ตั้งแต่ ${formatDate(d.since)}` : ''}`
  return ''
}

export const DocumentRow = ({ doc: d }: { doc: MyDocument }) => (
  <li>
    <div><Link to={docPath(d.type, d.id)}>{d.docNo || docLabel(d.type)}</Link> <span className="muted">{docLabel(d.type)}</span><div className="muted">{whereabouts(d) || d.title}</div></div>
    <div className="aside"><DocumentStatus doc={d} /></div>
  </li>
)
