import { useMutation } from '@tanstack/react-query'
import type { Schemas } from '../api/client'
import { ErrorNote, Field } from './ui'

interface Props<Row> {
  detail: string
  templateHref: string
  /** อ่านไฟล์บนเซิร์ฟเวอร์โดยยังไม่บันทึก */
  parse: (file: File) => Promise<{ rows: Row[]; errors: Schemas['BOQFileError'][] }>
  onImport: (rows: Row[]) => void
}

/** นำเข้า .xlsx หรือ .csv ลงตารางในฟอร์ม ถ้าพบข้อผิดพลาดจะไม่นำเข้าเลยและแสดงแถวที่ต้องแก้ */
export function FileImport<Row>({ detail, templateHref, parse: request, onImport }: Props<Row>) {
  const parse = useMutation({ mutationFn: request, onSuccess: (result) => { if (result.errors.length === 0) onImport(result.rows) } })
  const problems = parse.data?.errors ?? []
  return (
    <section className="card">
      <h2>นำเข้าจากไฟล์</h2>
      <p className="muted">{detail}</p>
      <div className="filters">
        <Field label="ไฟล์ .xlsx หรือ .csv">
          <input type="file" accept=".xlsx,.csv" disabled={parse.isPending}
            onChange={(e) => { const file = e.target.files?.[0]; if (file) parse.mutate(file); e.target.value = '' }} />
        </Field>
        <a className="button" href={templateHref} download>ดาวน์โหลดไฟล์แม่แบบ</a>
      </div>
      {parse.isPending && <p role="status" className="muted">กำลังอ่านไฟล์</p>}
      <ErrorNote error={parse.error} />
      {parse.data && problems.length === 0 && <p role="status">อ่านได้ {parse.data.rows.length} บรรทัด ตรวจในตารางด้านล่างแล้วบันทึก</p>}
      {problems.length > 0 && (
        <div role="alert">
          <p className="note bad">ยังไม่นำเข้า พบข้อผิดพลาด {problems.length} จุด แก้ในไฟล์แล้วเลือกใหม่</p>
          <div className="table-wrap error-list">
            <table>
              <thead><tr><th>แถวในไฟล์</th><th>ปัญหา</th></tr></thead>
              <tbody>{problems.map((p, i) => <tr key={i}><td>{p.row}</td><td>{p.message}</td></tr>)}</tbody>
            </table>
          </div>
        </div>
      )}
    </section>
  )
}

/** ตัวเลือกของ openapi-fetch สำหรับส่งไฟล์ดิบ ชนิดที่สร้างจาก OpenAPI ใช้ string แทนข้อมูล binary */
export const rawFile = (file: File) => ({
  body: file as unknown as string,
  bodySerializer: (body: string) => body as unknown as File,
  headers: { 'Content-Type': 'application/octet-stream' },
})
