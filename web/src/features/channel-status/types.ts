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
export type TimeRangeHours = 6 | 24 | 72 | 168

export type MonitorSubject = 'models' | 'channels'

export type HealthState = 'healthy' | 'warning' | 'critical' | 'unknown'

export type HealthFilter = 'all' | HealthState

export type SortOption =
  | 'default'
  | 'rate_desc'
  | 'rate_asc'
  | 'latency_asc'
  | 'latency_desc'

export type DetailQuickFilter = 'all' | 'issues'

export type OverallHealthState = 'operational' | 'degraded' | 'outage' | 'idle'

export type ChannelHealthBucket = {
  ts: number
  success_rate: number
  avg_latency_ms?: number
  requests?: number
  successes?: number
}

export type ChannelHealth = {
  id: number
  name: string
  status: number
  response_time: number
  test_time: number
  avg_latency_ms?: number
  model_count?: number
  success_rate?: number | null
  requests?: number
  successes?: number
  series?: ChannelHealthBucket[]
}

export type HeatmapSlot = {
  startTs: number
  endTs: number
  hasData: boolean
  successRate: number | null
  avgLatencyMs: number | null
  requests: number
  successes: number
}

export type ChannelMonitorRow = {
  id: string
  channelId: number
  name: string
  status: number
  health: HealthState
  successRate: number | null
  latencyMs: number
  avgLatencyMs: number
  probeLatencyMs: number
  testTime: number
  modelCount: number
  requests: number
  successes: number
  hasData: boolean
  activeSlots: number
  slots: HeatmapSlot[]
  order: number
}

export type ModelMonitorRow = {
  id: string
  modelName: string
  vendorName: string
  health: HealthState
  successRate: number | null
  avgLatencyMs: number
  avgTps: number
  hasData: boolean
  activeSlots: number
  slots: HeatmapSlot[]
  order: number
}

export type StatusSummary = {
  overallState: OverallHealthState
  overallRate: number | null
  avgLatencyMs: number
  latencyIsProbe: boolean
  servingChannels: number
  autoDisabledChannels: number
  totalChannels: number
  avgTps: number
  activeModels: number
  totalModels: number
}

export type GroupOption = {
  value: string
  label: string
  description: string
}
