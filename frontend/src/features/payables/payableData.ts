import { useQuery } from '@tanstack/react-query'
import { api, unwrap, type Schemas } from '../../api/client'

type Invoice = Schemas['APInvoiceSummary']

export const INVOICE_SOURCES: Record<Invoice['source'], string> = { PO: 'ใบสั่งซื้อ', IPC: 'งวดงานผู้รับเหมาช่วง', RETENTION: 'คืนเงินประกันผลงาน' }

/** หน้าของเอกสารต้นทาง */
export const sourcePath = (i: Invoice) => `${{ PO: '/purchase-orders', IPC: '/ipcs', RETENTION: '/retention-releases' }[i.source]}/${i.sourceId}`

export const isPayable = (i: Invoice) => i.status === 'MATCHED' || i.status === 'UNLOCKED'

export const useInvoices = () => useQuery({ queryKey: ['ap-invoices'], queryFn: () => unwrap(api.GET('/api/v1/ap-invoices')) })

export const useInvoice = (id: string) => useQuery({ queryKey: ['ap-invoice', id], queryFn: () => unwrap(api.GET('/api/v1/ap-invoices/{id}', { params: { path: { id } } })) })

export const usePayment = (id: string | undefined) =>
  useQuery({ queryKey: ['ap-payment', id], queryFn: () => unwrap(api.GET('/api/v1/ap-payments/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })
