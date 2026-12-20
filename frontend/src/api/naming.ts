import type { components } from './generated/schema'
import { request } from './client'

export type NamingSlot = components['schemas']['NamingSlot']
export type NamingSource = components['schemas']['NamingSource']
export type NamingTemplates = components['schemas']['NamingTemplates']
export type NamingSlotSpec = components['schemas']['NamingSlotSpec']
export type NamingVariableSpec = components['schemas']['NamingVariableSpec']
export type NamingCatalogResponse = components['schemas']['NamingCatalogResponse']
export type NamingPreviewRequest = components['schemas']['NamingPreviewRequest']
export type NamingPreviewResponse = components['schemas']['NamingPreviewResponse']
export type UpdateNamingRequest = components['schemas']['UpdateNamingRequest']
export type UpdateNamingResponse = components['schemas']['UpdateNamingResponse']

export const namingApi = {
  getCatalog: (repo?: string) => {
    const trimmed = repo?.trim()
    const suffix = trimmed ? `?repo=${encodeURIComponent(trimmed)}` : ''
    return request<NamingCatalogResponse>(`/api/v1/naming/catalog${suffix}`)
  },
  preview: (body: NamingPreviewRequest) =>
    request<NamingPreviewResponse>('/api/v1/naming/preview', {
      method: 'POST',
      body: JSON.stringify(body),
    }),
  update: (body: UpdateNamingRequest) =>
    request<UpdateNamingResponse>('/api/v1/naming', {
      method: 'PATCH',
      body: JSON.stringify(body),
    }),
}
