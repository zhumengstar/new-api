/*
Copyright (C) 2023-2026 QuantumNous

This program is free software: you can redistribute it and/or modify
it under the terms of the GNU Affero General Public License as
published by the Free Software Foundation, either version 3 of the
License, or (at your option) any later version.

This program is distributed in the hope that it will be useful,
but WITHOUT ANY WARRANTY; without even the implied warranty of
MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See the
GNU Affero General Public License for more details.

You should have received a copy of the GNU Affero General Public License
along with this program. If not, see <https://www.gnu.org/licenses/>.

For commercial licensing, please contact support@quantumnous.com
*/
import type { Channel } from '@/features/channels/types'
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import type {
  ChannelExclusiveUpdateRequest,
  UpstreamSourceDTO,
  UpdateUpstreamSourceRequest,
  ProbeUpstreamSourceRequest,
  ProbeUpstreamSourceResponse,
  ChannelTodayIncomeResponse,
  SyncUpstreamGroupsResponse,
} from './types'

export async function getChannelTodayIncome(
  force?: boolean
): Promise<ChannelTodayIncomeResponse> {
  const response = await api.get<{
    success: boolean
    message?: string
    data: ChannelTodayIncomeResponse
  }>('/api/channel/today_income', {
    params: force ? { force: 'true' } : undefined,
  })
  return requireServerSuccess(response.data).data
}

export async function getChannelSources(
  brief = false
): Promise<UpstreamSourceDTO[]> {
  const response = await api.get<{
    success: boolean
    message?: string
    data: UpstreamSourceDTO[]
  }>('/api/channel/sources', {
    params: brief ? { brief: 1 } : undefined,
  })
  const payload = requireServerSuccess(response.data)
  return Array.isArray(payload?.data) ? payload.data : []
}

export async function getChannelSourceDetail(
  baseUrl: string
): Promise<UpstreamSourceDTO | null> {
  const response = await api.get<{
    success: boolean
    message?: string
    data: UpstreamSourceDTO[]
  }>('/api/channel/sources', {
    params: { base_url: baseUrl, include_groups: 1 },
  })
  const list = requireServerSuccess(response.data).data
  return list && list.length > 0 ? list[0] : null
}

export async function updateChannelSource(
  data: UpdateUpstreamSourceRequest
): Promise<any> {
  const response = await api.put<{
    success: boolean
    message?: string
    data: any
  }>('/api/channel/sources', data)
  return requireServerSuccess(response.data).data
}

export async function deleteChannelSources(params: {
  baseUrls: string[]
  channelIds?: number[]
  deleteChannels?: boolean
}): Promise<any> {
  const response = await api.delete<{
    success: boolean
    message?: string
    data: {
      deleted_sources_count: number
      deleted_channels_count: number
    }
  }>('/api/channel/sources', {
    data: {
      base_urls: params.baseUrls,
      channel_ids: params.channelIds || [],
      delete_channels: params.deleteChannels ?? true,
    },
  })
  return requireServerSuccess(response.data)
}

export async function probeUpstreamSource(
  data: ProbeUpstreamSourceRequest
): Promise<{ message?: string; data: ProbeUpstreamSourceResponse }> {
  const response = await api.post<{
    success: boolean
    message?: string
    data: ProbeUpstreamSourceResponse
  }>('/api/channel/sources/probe', data, { timeout: 60000 })
  const res = requireServerSuccess(response.data)
  return { message: res.message, data: res.data }
}

export async function probeAllUpstreamSources(
  includeDisabled?: boolean
): Promise<{
  message?: string
  data: { total: number; updated: number; failed: number }
}> {
  const response = await api.post<{
    success: boolean
    message?: string
    data: { total: number; updated: number; failed: number }
  }>('/api/channel/sources/probe_all', undefined, {
    params: includeDisabled ? { include_disabled: 'true' } : undefined,
    timeout: 120000,
  })
  const res = requireServerSuccess(response.data)
  return { message: res.message, data: res.data }
}

export async function syncUpstreamSourceGroups(
  baseUrl: string,
  autoCreateKeys = true
): Promise<{ message?: string; data: SyncUpstreamGroupsResponse }> {
  const response = await api.post<{
    success: boolean
    message?: string
    data: SyncUpstreamGroupsResponse
  }>('/api/channel/sources/sync_groups', {
    base_url: baseUrl,
    auto_create_keys: autoCreateKeys,
  })
  const res = requireServerSuccess(response.data)
  return { message: res.message, data: res.data }
}

export async function syncAllUpstreamSourceGroups(
  autoCreateKeys = true
): Promise<{
  message?: string
  data: {
    total: number
    synced: number
    created_keys: number
    new_alerts: number
  }
}> {
  const response = await api.post<{
    success: boolean
    message?: string
    data: {
      total: number
      synced: number
      created_keys: number
      new_alerts: number
    }
  }>('/api/channel/sources/sync_all_groups', undefined, {
    params: { auto_create_keys: autoCreateKeys ? 'true' : 'false' },
  })
  const res = requireServerSuccess(response.data)
  return { message: res.message, data: res.data }
}

export async function ackUpstreamRatioAlerts(params: {
  base_url?: string
  alert_id?: string
  apply_to_local?: boolean
}): Promise<{ message?: string }> {
  const response = await api.post<{
    success: boolean
    message?: string
  }>('/api/channel/sources/ack_ratio_alerts', params)
  const res = requireServerSuccess(response.data)
  return { message: res.message }
}

export async function updateChannelExclusive(
  id: number,
  data: ChannelExclusiveUpdateRequest
): Promise<Channel> {
  const response = await api.put<{
    success: boolean
    message?: string
    data: Channel
  }>(`/api/channel/${id}/exclusive`, data)
  return requireServerSuccess(response.data).data
}

export async function updateChannelStatus(
  id: number,
  status: number
): Promise<boolean> {
  const response = await api.post<{
    success: boolean
    message?: string
    data: boolean
  }>(`/api/channel/${id}/status`, { status })
  return requireServerSuccess(response.data).data
}

export async function quickHandshakeUpstreamSource(data: {
  base_url: string
  access_token?: string
  refresh_token?: string
  user_id?: string
}): Promise<any> {
  const response = await api.post<{
    success: boolean
    message?: string
    data: any
  }>('/api/channel/sources/quick_handshake', data)
  return requireServerSuccess(response.data).data
}
