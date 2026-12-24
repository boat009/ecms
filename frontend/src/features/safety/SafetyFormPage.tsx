import { useState } from 'react'
import { Link, useNavigate } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { ProjectField } from '../../components/ProjectWbs'
import { ErrorNote, Field, PageHeader } from '../../components/ui'
import { todayInBangkok } from '../../lib/format'
import { useSave } from '../../lib/useSave'
import { RISK_LEVELS } from './riskLevels'

type Risk = Schemas['SafetyInput']['riskLevel']

export function SafetyFormPage() {
  const navigate = useNavigate()
  const [id] = useState(() => crypto.randomUUID())
  const [projectId, setProjectId] = useState('')
  const [reportDate, setReportDate] = useState(todayInBangkok())
  const [location, setLocation] = useState('')
  const [riskLevel, setRiskLevel] = useState<Risk | ''>('')
  const [finding, setFinding] = useState('')
  const [actionTaken, setActionTaken] = useState('')
  const [startedAt] = useState(() => new Date().toISOString())
  const { save, isPending, error, fields } = useSave(
    // หน้าเว็บส่งขึ้นระบบทันที จึงไม่มีช่วงออฟไลน์ให้ชดเชยเวลา
    (body: Omit<Schemas['SafetyInput'], keyof Schemas['Capture']>, key) =>
      unwrap(api.POST('/api/v1/safety-reports', { params: { header: { 'Idempotency-Key': key } }, body: { ...body, deviceCapturedAt: startedAt, monotonicElapsedMs: 0, lastServerOffsetMs: 0, lastServerSyncAt: startedAt } })),
    (saved) => void navigate(`/safety-reports/${saved.id}`),
  )
  return (
    <>
      <PageHeader title="บันทึกจุดเสี่ยง" detail="บันทึกแล้วแก้เนื้อหาไม่ได้ รูปถ่ายเพิ่มได้จากแอปมือถือ" />
      <form className="card form" noValidate onSubmit={(e) => { e.preventDefault(); if (riskLevel) save({ id, projectId, reportDate, location, riskLevel, finding, actionTaken }) }}>
        <ErrorNote error={error} />
        <div className="grid">
          <ProjectField value={projectId} onChange={setProjectId} error={fields.projectId} />
          <Field label="วันที่พบ" error={fields.reportDate}><input type="date" max={todayInBangkok()} value={reportDate} onChange={(e) => setReportDate(e.target.value)} required /></Field>
          <Field label="จุดที่พบ" error={fields.location}><input value={location} onChange={(e) => setLocation(e.target.value)} required /></Field>
          <Field label="ระดับความเสี่ยง" error={fields.riskLevel}>
            <select value={riskLevel} onChange={(e) => setRiskLevel(e.target.value as Risk | '')} required>
              <option value="">เลือกระดับ</option>
              {(Object.keys(RISK_LEVELS) as Risk[]).map((r) => <option key={r} value={r}>{RISK_LEVELS[r][0]}</option>)}
            </select>
          </Field>
        </div>
        <Field label="สิ่งที่พบ" error={fields.finding}><textarea rows={3} value={finding} onChange={(e) => setFinding(e.target.value)} required /></Field>
        <Field label="การแก้ไขที่ทำแล้ว (ถ้ามี)" error={fields.actionTaken}><textarea rows={2} value={actionTaken} onChange={(e) => setActionTaken(e.target.value)} /></Field>
        <div className="actions">
          <button type="submit" className="primary" disabled={isPending || !projectId || !location.trim() || !riskLevel || !finding.trim()}>บันทึก</button>
          <Link className="button" to="/safety-reports">ยกเลิก</Link>
        </div>
      </form>
    </>
  )
}
