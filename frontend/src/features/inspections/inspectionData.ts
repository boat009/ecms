import { useQuery } from '@tanstack/react-query'
import { api, unwrap, type Schemas } from '../../api/client'

export const INSPECTION_PURPOSES: Record<Schemas['InspectionSummary']['purpose'], string> = {
  SUBCON_WORK: 'งานผู้รับเหมาช่วง', MATERIAL_SPEC: 'วัสดุตรงสเปก', CONSUMABLE_RETURN: 'สภาพวัสดุก่อนคืนคลัง', EQUIPMENT_RETURN: 'สภาพอุปกรณ์ก่อนส่งคืน',
}

export const useInspection = (id: string | undefined) =>
  useQuery({ queryKey: ['inspection', id], queryFn: () => unwrap(api.GET('/api/v1/inspections/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })
