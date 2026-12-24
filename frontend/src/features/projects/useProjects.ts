import { useQuery } from '@tanstack/react-query'
import { api, unwrap } from '../../api/client'

export const useProjects = () => useQuery({ queryKey: ['projects'], queryFn: () => unwrap(api.GET('/api/v1/projects')) })

export const useProject = (id: string | undefined) =>
  useQuery({ queryKey: ['project', id], queryFn: () => unwrap(api.GET('/api/v1/projects/{id}', { params: { path: { id: id ?? '' } } })), enabled: !!id })

/** เรียกได้เฉพาะผู้ที่แก้โครงการได้ */
export const useLeads = () => useQuery({ queryKey: ['project-leads'], queryFn: () => unwrap(api.GET('/api/v1/project-leads')) })

export const useProjectWbs = (projectId: string) =>
  useQuery({
    queryKey: ['wbs', projectId],
    queryFn: () => unwrap(api.GET('/api/v1/projects/{id}/wbs', { params: { path: { id: projectId } } })),
    enabled: projectId !== '',
  })
