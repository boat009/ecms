import type { UseQueryResult } from '@tanstack/react-query'
import type { ReactNode } from 'react'
import { useFilter } from './Filters'
import { Empty, ErrorNote, Loading, PageHeader, type StatusCode } from './ui'

export interface Column<T> {
  head: string
  cell: (row: T, index: number) => ReactNode
  num?: boolean
}

type Columns<T> = (Column<T> | false)[]

const shown = <T,>(columns: Columns<T>) => columns.filter((c): c is Column<T> => c !== false)

/** คอลัมน์ที่เป็น false จะถูกซ่อน เช่น คอลัมน์ราคาของผู้ที่ไม่มีสิทธิ์เห็นต้นทุน */
export function Table<T>({ columns, rows, rowKey, foot }: { columns: Columns<T>; rows: T[]; rowKey: (row: T) => string | number; foot?: ReactNode }) {
  const cells = shown(columns)
  return (
    <div className="table-wrap">
      <table>
        <thead><tr>{cells.map((c) => <th key={c.head} className={c.num ? 'num' : ''}>{c.head}</th>)}</tr></thead>
        <tbody>
          {rows.map((r, i) => <tr key={rowKey(r)}>{cells.map((c) => <td key={c.head} className={c.num ? 'num' : ''}>{c.cell(r, i)}</td>)}</tr>)}
        </tbody>
        {foot && <tfoot>{foot}</tfoot>}
      </table>
    </div>
  )
}

/** หน้าทะเบียนเอกสารที่ค้นหาและกรองสถานะได้ */
export function Register<T extends { id: string; status: StatusCode }>({ title, detail, actions, list, columns, text, empty, children }: {
  title: string
  detail?: ReactNode
  actions?: ReactNode
  list: UseQueryResult<T[]>
  columns: Columns<T>
  text: (row: T) => string
  empty: string
  children?: ReactNode
}) {
  const { rows, filters } = useFilter(list.data, text)
  return (
    <>
      <PageHeader title={title} detail={detail} actions={actions} />
      {children}
      <ErrorNote error={list.error} />
      {list.isPending && <Loading />}
      {list.data?.length === 0 && <Empty>{empty}</Empty>}
      {filters}
      {!!list.data?.length && rows.length === 0 && <Empty>ไม่พบรายการที่ตรงกับตัวกรอง</Empty>}
      {rows.length > 0 && <Table columns={columns} rows={rows} rowKey={(r) => r.id} />}
    </>
  )
}

export const Details = ({ items }: { items: [label: string, value: ReactNode][] }) => (
  <dl>{items.filter(([, v]) => v !== null && v !== undefined && v !== '' && v !== false).map(([label, value]) => <div key={label}><dt>{label}</dt><dd>{value}</dd></div>)}</dl>
)

export const ItemCell = ({ name, code, note }: { name: string; code: string; note?: ReactNode }) => <>{name}<div className="muted">{code}{note && <> · {note}</>}</div></>
