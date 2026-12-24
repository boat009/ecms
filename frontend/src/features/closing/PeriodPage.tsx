import { useQuery } from '@tanstack/react-query'
import { useState } from 'react'
import { Link, useParams } from 'react-router'
import { api, unwrap, type Schemas } from '../../api/client'
import { can, useMe } from '../../app/auth'
import { ReasonForm } from '../../components/ReasonForm'
import { Table } from '../../components/Table'
import { Empty, ErrorNote, Loading, PageHeader, Status } from '../../components/ui'
import { subtract } from '../../lib/decimal'
import { formatBaht, formatMonth, formatQty } from '../../lib/format'
import { useAction } from '../../lib/useSave'
import { AGING_BUCKETS } from '../receivables/billingData'
import { PeriodStatus } from './PeriodStatus'

type Project = Schemas['PeriodProject']

const STATES: Record<Project['state'], [string, string]> = {
  NO_CONTRACT: ['ยังไม่มีสัญญา', ''], EAC_MISSING: ['รอ EAC', 'bad'], NOT_RUN: ['ยังไม่รัน', 'warn'], STALE: ['ข้อมูลเปลี่ยน ต้องรันใหม่', 'warn'], DONE: ['ตรงกับข้อมูลล่าสุด', 'ok'],
}
const LEVELS: Record<Schemas['PeriodCheck']['level'], [string, string]> = { OK: ['ผ่าน', 'ok'], WARN: ['ควรตรวจ', 'warn'], BLOCK: ['ต้องแก้ก่อนปิด', 'bad'] }

const baht = (value: string | null) => (value === null ? '-' : formatBaht(value))

export function PeriodPage() {
  const { period = '' } = useParams()
  const me = useMe()
  const { data: p, error } = useQuery({ queryKey: ['period', period], queryFn: () => unwrap(api.GET('/api/v1/accounting-periods/{period}', { params: { path: { period } } })) })
  const [form, setForm] = useState<'CLOSE' | 'REOPEN'>()
  const params = { path: { period } }
  const recognize = useAction(() => unwrap(api.POST('/api/v1/accounting-periods/{period}/recognize', { params })))
  const close = useAction(() => unwrap(api.POST('/api/v1/accounting-periods/{period}/close', { params })))
  const reopen = useAction((reason: string) => unwrap(api.POST('/api/v1/accounting-periods/{period}/reopen', { params, body: { reason } })))
  if (error) return <ErrorNote error={error} />
  if (!p) return <Loading />
  const hide = () => setForm(undefined)
  const blocked = p.checks.some((c) => c.level === 'BLOCK')
  const warnings = p.checks.filter((c) => c.level === 'WARN').length
  return (
    <>
      <PageHeader title={`งวด ${formatMonth(p.period)}`} detail={<><PeriodStatus value={p.status} /> {p.closedBy && p.status === 'CLOSED' && `ปิดโดย ${p.closedBy}`}</>}
        actions={
          <>
            {p.reopenId && <Link className="button" to={`/closing/reopens/${p.reopenId}`}>คำขอเปิดงวดล่าสุด</Link>}
            {p.actions.includes('REOPEN') && <button type="button" onClick={() => setForm('REOPEN')}>ขอเปิดงวด</button>}
            {p.actions.includes('RECOGNIZE') && <button type="button" className="primary" disabled={recognize.isPending} onClick={() => recognize.mutate(undefined)}>{recognize.isPending ? 'กำลังคำนวณ' : 'รับรู้รายได้งวดนี้'}</button>}
            {p.status !== 'CLOSED' && can(me, 'closing', 'UPDATE') && <button type="button" className="primary" disabled={blocked || !p.actions.includes('CLOSE')} onClick={() => setForm('CLOSE')}>ปิดงวด</button>}
          </>
        } />
      <ErrorNote error={recognize.error} />
      {form === 'CLOSE' && (
        <section className="card">
          <h2>ปิดงวด {formatMonth(p.period)}</h2>
          <p>หลังปิดแล้วลงบัญชีย้อนหลังในงวดนี้ไม่ได้ การเปิดใหม่ต้องให้ผู้จัดการบัญชีและ CFO อนุมัติ</p>
          {warnings > 0 && <p className="note warn">ยังมี {warnings} ข้อที่ควรตรวจ ปิดงวดได้ แต่ระบบจะบันทึกไว้ในประวัติ</p>}
          <ErrorNote error={close.error} />
          <div className="actions">
            <button type="button" className="primary" disabled={close.isPending} onClick={() => close.mutate(undefined, { onSuccess: hide })}>ยืนยันปิดงวด</button>
            <button type="button" onClick={hide}>ยังไม่ปิด</button>
          </div>
        </section>
      )}
      {form === 'REOPEN' && <ReasonForm title={`ขอเปิดงวด ${formatMonth(p.period)}`} detail="ส่งให้ผู้จัดการบัญชีและ CFO อนุมัติตาม TOA #25" confirm="ส่งคำขอ" isPending={reopen.isPending} error={reopen.error} onConfirm={(reason) => reopen.mutate(reason, { onSuccess: hide })} onClose={hide} />}
      {p.checks.length > 0 && (
        <section className="card">
          <h2>รายการตรวจก่อนปิดงวด</h2>
          <Table rows={p.checks} rowKey={(c) => c.code}
            columns={[
              { head: 'รายการ', cell: (c) => <>{c.title}{c.detail && <div className="muted">{c.detail}</div>}</> },
              { head: 'ผล', cell: (c) => <span className={`tag ${LEVELS[c.level][1]}`}>{LEVELS[c.level][0]}</span> },
              { head: '', cell: (c) => c.link && c.level !== 'OK' && <Link to={c.link}>ไปแก้ไข</Link> },
            ]} />
        </section>
      )}
      <section className="card">
        <h2>รายได้ตามอัตราส่วนงานที่ทำเสร็จ (POC)</h2>
        <p className="muted">หน่วยเป็นบาท สินทรัพย์ตามสัญญาคือรายได้ที่รับรู้แล้วแต่ยังไม่วางบิล ยอดติดลบคือหนี้สินตามสัญญา</p>
        {p.projects.length === 0 && <Empty>ไม่มีโครงการในงวดนี้</Empty>}
        {p.projects.length > 0 && (
          <Table rows={p.projects} rowKey={(x) => x.projectId}
            columns={[
              { head: 'โครงการ', cell: (x) => <div className="wide-name">{x.projectCode} <span className={`tag ${STATES[x.state][1]}`}>{STATES[x.state][0]}</span><div className="muted">{x.projectName}</div></div> },
              { head: 'มูลค่าสัญญา', num: true, cell: (x) => baht(x.contractValue) },
              { head: 'EAC', num: true, cell: (x) => (x.eacId ? <Link to={`/eac/${x.eacId}`}>{x.eac ? formatBaht(x.eac) : 'รออนุมัติ'}</Link> : '-') },
              { head: 'ต้นทุนสะสม (POC)', num: true, cell: (x) => <>{formatBaht(x.pocCost)}{x.pocPct && <div className="muted">{formatQty(x.pocPct)}%</div>}</> },
              { head: 'รายได้สะสม', num: true, cell: (x) => baht(x.revenue) },
              { head: 'รายได้งวดนี้', num: true, cell: (x) => (x.revenue ? formatBaht(subtract(x.revenue, x.previousRevenue, 2)) : '-') },
              { head: 'สินทรัพย์ตามสัญญา', num: true, cell: (x) => <>{baht(x.contractBalance)}<div className="muted">วางบิล {formatBaht(x.billing)}</div></> },
            ]} />
        )}
      </section>
      {p.provisions.length > 0 && (
        <section className="card">
          <h2>สำรองสัญญาขาดทุน</h2>
          <Table rows={p.provisions} rowKey={(x) => x.id}
            columns={[
              { head: 'เลขที่', cell: (x) => <><Link to={`/closing/provisions/${x.id}`}>{x.docNo}</Link><div className="muted">{x.projectCode}</div></> },
              { head: 'ขาดทุนที่คาด (บาท)', num: true, cell: (x) => formatBaht(x.expectedLoss) },
              { head: 'รับรู้แล้ว (บาท)', num: true, cell: (x) => formatBaht(x.recognizedLoss) },
              { head: 'สำรองที่ต้องมี (บาท)', num: true, cell: (x) => formatBaht(x.requiredBalance) },
              { head: 'ปรับงวดนี้ (บาท)', num: true, cell: (x) => <b>{formatBaht(x.adjustment)}</b> },
              { head: 'สถานะ', cell: (x) => <Status value={x.status} /> },
            ]} />
        </section>
      )}
      {p.ecl.length > 0 && (
        <section className="card">
          <h2>ค่าเผื่อผลขาดทุนด้านเครดิต (ECL)</h2>
          <Table rows={p.ecl} rowKey={(x) => x.projectCode + x.bucket}
            columns={[
              { head: 'โครงการ', cell: (x) => x.projectCode },
              { head: 'ช่วงอายุ', cell: (x) => AGING_BUCKETS[x.bucket] },
              { head: 'ลูกหนี้ (บาท)', num: true, cell: (x) => formatBaht(x.exposure) },
              { head: 'อัตรา', num: true, cell: (x) => `${formatQty(x.lossRate)}%` },
              { head: 'ค่าเผื่อ (บาท)', num: true, cell: (x) => formatBaht(x.provision) },
            ]} />
        </section>
      )}
    </>
  )
}
