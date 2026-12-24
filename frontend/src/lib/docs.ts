/** หน้ารายละเอียดของเอกสารแต่ละชนิดในกล่องรออนุมัติ */
const PATHS: Record<string, string> = { SITE_PR: '/requisitions', ITEM: '/items', VENDOR: '/vendors', CLIENT_CONTRACT: '/contracts', BOQ: '/boq', REBASELINE: '/timeline/baselines', DAILY_REPORT: '/daily-reports' }

export const docPath = (docType: string, docId: string) => `${PATHS[docType] ?? '/approvals'}/${docId}`

const FIELD_GROUPS: Record<string, string> = { lines: 'บรรทัดที่', milestones: 'งวดที่', guarantees: 'หนังสือค้ำประกันที่', tasks: 'งานที่' }

/** แปลงชื่อช่องจาก API เช่น lines.0.qty เป็น "บรรทัดที่ 1" */
export function fieldLabel(field: string): string {
  const [group = '', index = ''] = field.split('.')
  return FIELD_GROUPS[group] && index ? `${FIELD_GROUPS[group]} ${Number(index) + 1}: ` : ''
}
