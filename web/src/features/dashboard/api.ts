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
import { api } from '@/lib/api'

import type {
  FlowQuotaDataItem,
  QuotaDataItem,
  UptimeGroupResult,
} from './types'

// ============================================================================
// Dashboard APIs
// ============================================================================

// ----------------------------------------------------------------------------
// Quota & Usage Data
// ----------------------------------------------------------------------------

export interface UserRequestSummary {
  prompt_tokens: number
  completion_tokens: number
  average_use_time: number | null
}

export async function getUserRequestSummary(
  params: { start_timestamp: number; end_timestamp: number },
  signal?: AbortSignal
) {
  const res = await api.get<{
    success: boolean
    data: UserRequestSummary
  }>('/api/data/self/summary', { params, signal })
  return res.data
}

export interface ModelUsageSummary {
  count: number
  input_tokens: number
  output_tokens: number
  cache_tokens: number
  cache_read_tokens: number
  cache_write_tokens: number
  quota: number
  standard_quota: number | null
  average_use_time: number | null
}

export async function getModelUsageSummary(
  params: { start_timestamp: number; end_timestamp: number; username?: string },
  isAdmin: boolean,
  signal?: AbortSignal
) {
  const endpoint = isAdmin
    ? '/api/data/model-summary'
    : '/api/data/model-summary/self'
  const res = await api.get<{ success: boolean; data: ModelUsageSummary }>(
    endpoint,
    { params, signal }
  )
  return res.data
}

// Get user quota data within a time range
// Admin users get all users' data by default.
export async function getUserQuotaDates(
  params: {
    start_timestamp: number
    end_timestamp: number
    default_time?: string
    username?: string
  },
  isAdmin = false
) {
  const endpoint = isAdmin ? '/api/data' : '/api/data/self'
  const res = await api.get<{ success: boolean; data: QuotaDataItem[] }>(
    endpoint,
    { params }
  )
  return res.data
}

// ----------------------------------------------------------------------------
// System Monitoring
// ----------------------------------------------------------------------------

export async function getUserQuotaDataByUsers(params: {
  start_timestamp: number
  end_timestamp: number
}) {
  const res = await api.get<{ success: boolean; data: QuotaDataItem[] }>(
    '/api/data/users',
    { params }
  )
  return res.data
}

export async function getFlowQuotaDates(
  params: {
    start_timestamp: number
    end_timestamp: number
    default_time?: string
    username?: string
  },
  isAdmin = false
) {
  const endpoint = isAdmin ? '/api/data/flow' : '/api/data/flow/self'
  const res = await api.get<{
    success: boolean
    data?: FlowQuotaDataItem[]
    message?: string
  }>(endpoint, { params })
  return res.data
}

// Get uptime monitoring status for all services
export async function getUptimeStatus() {
  const res = await api.get<{ success: boolean; data: UptimeGroupResult[] }>(
    '/api/uptime/status'
  )
  return res.data
}
