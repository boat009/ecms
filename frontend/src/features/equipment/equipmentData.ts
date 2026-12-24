import { useQuery } from '@tanstack/react-query'
import { api, unwrap } from '../../api/client'

export const EQUIPMENT_KINDS = { HQ_TO_SITE: 'ยืมจากคลัง HQ', SITE_TO_HQ: 'ส่งคืนคลัง HQ' }
export const LOSS_KINDS = { LOST: 'สูญหาย', DAMAGED: 'ชำรุด' }

export const useHoldings = () => useQuery({ queryKey: ['equipment-holdings'], queryFn: () => unwrap(api.GET('/api/v1/equipment-holdings')) })

export const useEquipmentTransfer = (id: string | undefined) =>
  useQuery({ queryKey: ['equipment-transfer', id], queryFn: () => unwrap(api.GET('/api/v1/equipment-transfers/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })

export const useLoss = (id: string | undefined) =>
  useQuery({ queryKey: ['equipment-loss', id], queryFn: () => unwrap(api.GET('/api/v1/equipment-losses/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })

export const useRentalRate = (id: string | undefined) =>
  useQuery({ queryKey: ['rental-rate', id], queryFn: () => unwrap(api.GET('/api/v1/rental-rates/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })
