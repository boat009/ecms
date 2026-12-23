import type { Schemas } from '../../api/client'

export const RISK_LEVELS: Record<Schemas['SafetySummary']['riskLevel'], [label: string, tone: string]> = { LOW: ['ต่ำ', ''], MEDIUM: ['ปานกลาง', 'warn'], HIGH: ['สูง', 'bad'] }
