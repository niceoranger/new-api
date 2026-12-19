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
import { getSuccessRateLevel } from '@/features/performance-metrics/lib/format'
import type {
  PerfModelSummary,
  PerformanceSummary,
  SuccessRatePoint,
} from '@/features/performance-metrics/types'
import type { PricingModel } from '@/features/pricing/types'

import type {
  ChannelHealth,
  ChannelHealthBucket,
  ChannelMonitorRow,
  HealthFilter,
  HealthState,
  HeatmapSlot,
  ModelMonitorRow,
  OverallHealthState,
  SortOption,
  StatusSummary,
  TimeRangeHours,
} from '../types'

export const CHANNEL_STATUS_ENABLED = 1
export const CHANNEL_STATUS_AUTO_DISABLED = 3

export type TimeRangeSpec = {
  hours: TimeRangeHours
  shortLabelKey: string
  windowLabelKey: string
  startLabelKey: string
  channelBucketSeconds: number
  channelSlots: number
  channelIntervalKey: string
  modelBucketSeconds: number
  modelSlots: number
  modelIntervalKey: string
}

export const TIME_RANGE_OPTIONS: readonly TimeRangeSpec[] = [
  {
    hours: 6,
    shortLabelKey: '6h',
    windowLabelKey: 'Last 6 hours',
    startLabelKey: '6 hours ago',
    channelBucketSeconds: 900,
    channelSlots: 24,
    channelIntervalKey: '15 min',
    modelBucketSeconds: 3600,
    modelSlots: 6,
    modelIntervalKey: '1 hour',
  },
  {
    hours: 24,
    shortLabelKey: '24h',
    windowLabelKey: 'Last 24 hours',
    startLabelKey: '24 hours ago',
    channelBucketSeconds: 3600,
    channelSlots: 24,
    channelIntervalKey: '1 hour',
    modelBucketSeconds: 3600,
    modelSlots: 24,
    modelIntervalKey: '1 hour',
  },
  {
    hours: 72,
    shortLabelKey: '3d',
    windowLabelKey: 'Last 3 days',
    startLabelKey: '3 days ago',
    channelBucketSeconds: 10800,
    channelSlots: 24,
    channelIntervalKey: '3 hours',
    modelBucketSeconds: 10800,
    modelSlots: 24,
    modelIntervalKey: '3 hours',
  },
  {
    hours: 168,
    shortLabelKey: '7d',
    windowLabelKey: 'Last 7 days',
    startLabelKey: '7 days ago',
    channelBucketSeconds: 21600,
    channelSlots: 28,
    channelIntervalKey: '6 hours',
    modelBucketSeconds: 21600,
    modelSlots: 28,
    modelIntervalKey: '6 hours',
  },
]

export function getTimeRangeSpec(hours: TimeRangeHours): TimeRangeSpec {
  return (
    TIME_RANGE_OPTIONS.find((item) => item.hours === hours) ??
    TIME_RANGE_OPTIONS[1]
  )
}

export function classifyRateHealth(rate: number | null): HealthState {
  if (rate == null || !Number.isFinite(rate)) return 'unknown'
  const level = getSuccessRateLevel(rate)
  if (level === 'excellent' || level === 'good') return 'healthy'
  if (level === 'warning') return 'warning'
  if (level === 'critical') return 'critical'
  return 'unknown'
}

export function classifyChannelHealth(
  status: number,
  rate: number | null
): HealthState {
  if (status === CHANNEL_STATUS_AUTO_DISABLED) return 'warning'
  if (status !== CHANNEL_STATUS_ENABLED) return 'unknown'
  return classifyRateHealth(rate)
}

export function resolveChannelRate(row: ChannelHealth): number | null {
  if (
    typeof row.success_rate === 'number' &&
    Number.isFinite(row.success_rate)
  ) {
    return row.success_rate
  }
  const requests = row.requests ?? 0
  if (requests > 0) {
    return ((row.successes ?? 0) / requests) * 100
  }
  return null
}

function createEmptySlots(
  nowSec: number,
  bucketSeconds: number,
  slotCount: number
): HeatmapSlot[] {
  const safeNow = Math.max(0, Math.floor(nowSec))
  const currentBucket = safeNow - (safeNow % bucketSeconds)
  const firstBucket = Math.max(
    0,
    currentBucket - (slotCount - 1) * bucketSeconds
  )
  const slots: HeatmapSlot[] = []
  for (let i = 0; i < slotCount; i += 1) {
    const startTs = firstBucket + i * bucketSeconds
    slots.push({
      startTs,
      endTs: startTs + bucketSeconds,
      hasData: false,
      successRate: null,
      avgLatencyMs: null,
      requests: 0,
      successes: 0,
    })
  }
  return slots
}

export function buildChannelSlots(
  series: readonly ChannelHealthBucket[] | undefined,
  nowSec: number,
  hours: TimeRangeHours
): HeatmapSlot[] {
  const spec = getTimeRangeSpec(hours)
  const slots = createEmptySlots(
    nowSec,
    spec.channelBucketSeconds,
    spec.channelSlots
  )
  if (!series || series.length === 0 || slots.length === 0) return slots

  const firstTs = slots[0].startTs
  const step = spec.channelBucketSeconds
  for (const point of series) {
    if (!Number.isFinite(point.ts) || !Number.isFinite(point.success_rate)) {
      continue
    }
    const index = Math.floor((point.ts - firstTs) / step)
    if (index < 0 || index >= slots.length) continue
    slots[index] = {
      startTs: slots[index].startTs,
      endTs: slots[index].endTs,
      hasData: true,
      successRate: Math.min(100, Math.max(0, point.success_rate)),
      avgLatencyMs:
        typeof point.avg_latency_ms === 'number' && point.avg_latency_ms > 0
          ? point.avg_latency_ms
          : null,
      requests: point.requests ?? 0,
      successes: point.successes ?? 0,
    }
  }
  return slots
}

export function buildModelSlots(
  series: readonly SuccessRatePoint[] | undefined,
  nowSec: number,
  hours: TimeRangeHours
): HeatmapSlot[] {
  const spec = getTimeRangeSpec(hours)
  const slots = createEmptySlots(
    nowSec,
    spec.modelBucketSeconds,
    spec.modelSlots
  )
  if (!series || series.length === 0 || slots.length === 0) return slots

  const firstTs = slots[0].startTs
  const step = spec.modelBucketSeconds
  const sums = Array.from({ length: slots.length }, () => 0)
  const counts = Array.from({ length: slots.length }, () => 0)

  for (const point of series) {
    if (!Number.isFinite(point.ts) || !Number.isFinite(point.success_rate)) {
      continue
    }
    const index = Math.floor((point.ts - firstTs) / step)
    if (index < 0 || index >= slots.length) continue
    sums[index] += Math.min(100, Math.max(0, point.success_rate))
    counts[index] += 1
  }

  for (let i = 0; i < slots.length; i += 1) {
    if (counts[i] === 0) continue
    slots[i] = {
      ...slots[i],
      hasData: true,
      successRate: Math.round((sums[i] / counts[i]) * 100) / 100,
    }
  }
  return slots
}

export function buildChannelMonitorRows(
  channels: readonly ChannelHealth[],
  nowSec: number,
  hours: TimeRangeHours
): ChannelMonitorRow[] {
  return channels.map((row, index) => {
    const successRate = resolveChannelRate(row)
    const avgLatencyMs =
      typeof row.avg_latency_ms === 'number' && row.avg_latency_ms > 0
        ? row.avg_latency_ms
        : 0
    const probeLatencyMs = row.response_time > 0 ? row.response_time : 0
    const slots = buildChannelSlots(row.series, nowSec, hours)
    const activeSlots = slots.filter((slot) => slot.hasData).length
    return {
      id: `channel-${row.id}`,
      channelId: row.id,
      name: row.name,
      status: row.status,
      health: classifyChannelHealth(row.status, successRate),
      successRate,
      latencyMs: avgLatencyMs > 0 ? avgLatencyMs : probeLatencyMs,
      avgLatencyMs,
      probeLatencyMs,
      testTime: row.test_time,
      modelCount: row.model_count ?? 0,
      requests: row.requests ?? 0,
      successes: row.successes ?? 0,
      hasData: successRate !== null || activeSlots > 0,
      activeSlots,
      slots,
      order: index,
    }
  })
}

export function buildModelMonitorRows(
  perfModels: readonly PerfModelSummary[],
  pricingModels: readonly PricingModel[],
  selectedGroup: string,
  nowSec: number,
  hours: TimeRangeHours
): ModelMonitorRow[] {
  const vendorByModel = new Map<string, string>()
  for (const model of pricingModels) {
    if (model.vendor_name) {
      vendorByModel.set(model.model_name, model.vendor_name)
    }
  }

  const rows: ModelMonitorRow[] = []
  const seen = new Set<string>()

  for (const perf of perfModels) {
    if (!perf.model_name || seen.has(perf.model_name)) continue
    seen.add(perf.model_name)
    const rate = Number.isFinite(perf.success_rate) ? perf.success_rate : null
    const slots = buildModelSlots(perf.recent_success_series, nowSec, hours)
    const activeSlots = slots.filter((slot) => slot.hasData).length
    rows.push({
      id: `model-${perf.model_name}`,
      modelName: perf.model_name,
      vendorName: vendorByModel.get(perf.model_name) ?? '',
      health: classifyRateHealth(rate),
      successRate: rate,
      avgLatencyMs: perf.avg_latency_ms > 0 ? perf.avg_latency_ms : 0,
      avgTps: perf.avg_tps > 0 ? perf.avg_tps : 0,
      hasData: rate !== null || activeSlots > 0,
      activeSlots,
      slots,
      order: rows.length,
    })
  }

  for (const model of pricingModels) {
    if (!model.model_name || seen.has(model.model_name)) continue
    if (
      selectedGroup &&
      model.enable_groups.length > 0 &&
      !model.enable_groups.includes(selectedGroup)
    ) {
      continue
    }
    seen.add(model.model_name)
    rows.push({
      id: `model-${model.model_name}`,
      modelName: model.model_name,
      vendorName: model.vendor_name ?? '',
      health: 'unknown',
      successRate: null,
      avgLatencyMs: 0,
      avgTps: 0,
      hasData: false,
      activeSlots: 0,
      slots: buildModelSlots(undefined, nowSec, hours),
      order: rows.length,
    })
  }

  return rows
}

type SortableRow = {
  order: number
  health: HealthState
  successRate: number | null
}

function compareNullableAsc(a: number | null, b: number | null): number {
  if (a === null && b === null) return 0
  if (a === null) return 1
  if (b === null) return -1
  return a - b
}

function compareNullableDesc(a: number | null, b: number | null): number {
  if (a === null && b === null) return 0
  if (a === null) return 1
  if (b === null) return -1
  return b - a
}

function sortRows<T extends SortableRow>(
  rows: readonly T[],
  sort: SortOption,
  getLatency: (row: T) => number
): T[] {
  const copy = [...rows]
  if (sort === 'default') {
    return copy.sort((a, b) => a.order - b.order)
  }
  return copy.sort((a, b) => {
    let diff = 0
    if (sort === 'rate_desc') {
      diff = compareNullableDesc(a.successRate, b.successRate)
    } else if (sort === 'rate_asc') {
      diff = compareNullableAsc(a.successRate, b.successRate)
    } else if (sort === 'latency_asc') {
      const la = getLatency(a)
      const lb = getLatency(b)
      diff = compareNullableAsc(la > 0 ? la : null, lb > 0 ? lb : null)
    } else if (sort === 'latency_desc') {
      const la = getLatency(a)
      const lb = getLatency(b)
      diff = compareNullableDesc(la > 0 ? la : null, lb > 0 ? lb : null)
    }
    return diff !== 0 ? diff : a.order - b.order
  })
}

export function filterChannelRows(
  rows: readonly ChannelMonitorRow[],
  filters: { search: string; health: HealthFilter; sort: SortOption }
): ChannelMonitorRow[] {
  const query = filters.search.trim().toLowerCase()
  const filtered = rows.filter((row) => {
    if (filters.health !== 'all' && row.health !== filters.health) return false
    if (query && !row.name.toLowerCase().includes(query)) return false
    return true
  })
  return sortRows(filtered, filters.sort, (row) => row.latencyMs)
}

export function filterModelRows(
  rows: readonly ModelMonitorRow[],
  filters: {
    search: string
    vendor: string
    health: HealthFilter
    sort: SortOption
  }
): ModelMonitorRow[] {
  const query = filters.search.trim().toLowerCase()
  const filtered = rows.filter((row) => {
    if (filters.health !== 'all' && row.health !== filters.health) return false
    if (filters.vendor !== 'all' && row.vendorName !== filters.vendor) {
      return false
    }
    if (
      query &&
      !row.modelName.toLowerCase().includes(query) &&
      !row.vendorName.toLowerCase().includes(query)
    ) {
      return false
    }
    return true
  })
  return sortRows(filtered, filters.sort, (row) => row.avgLatencyMs)
}

export function computeStatusSummary(
  channels: readonly ChannelMonitorRow[],
  perfSummary: PerformanceSummary | null | undefined,
  models: readonly ModelMonitorRow[]
): StatusSummary {
  const totalChannels = channels.length
  const servingChannels = channels.filter(
    (row) => row.status === CHANNEL_STATUS_ENABLED
  ).length
  const autoDisabledChannels = channels.filter(
    (row) => row.status === CHANNEL_STATUS_AUTO_DISABLED
  ).length
  const activeModels = models.filter((row) => row.hasData).length
  const totalModels = models.length

  let overallRate: number | null = null
  if (perfSummary && Number.isFinite(perfSummary.success_rate)) {
    overallRate = perfSummary.success_rate
  } else {
    const totalRequests = channels.reduce((sum, row) => sum + row.requests, 0)
    const totalSuccesses = channels.reduce((sum, row) => sum + row.successes, 0)
    if (totalRequests > 0) {
      overallRate = (totalSuccesses / totalRequests) * 100
    } else {
      const rates = channels
        .map((row) => row.successRate)
        .filter((value): value is number => value !== null)
      if (rates.length > 0) {
        overallRate =
          rates.reduce((sum, value) => sum + value, 0) / rates.length
      }
    }
  }

  let avgLatencyMs = 0
  let latencyIsProbe = false
  if (perfSummary && perfSummary.avg_latency_ms > 0) {
    avgLatencyMs = perfSummary.avg_latency_ms
  } else {
    const windowLatencies = channels
      .map((row) => row.avgLatencyMs)
      .filter((value) => value > 0)
    if (windowLatencies.length > 0) {
      avgLatencyMs =
        windowLatencies.reduce((sum, value) => sum + value, 0) /
        windowLatencies.length
    } else {
      const probeLatencies = channels
        .map((row) => row.probeLatencyMs)
        .filter((value) => value > 0)
      if (probeLatencies.length > 0) {
        avgLatencyMs =
          probeLatencies.reduce((sum, value) => sum + value, 0) /
          probeLatencies.length
        latencyIsProbe = true
      }
    }
  }

  const avgTps =
    perfSummary && perfSummary.avg_tps > 0 ? perfSummary.avg_tps : 0

  const hasCriticalChannel = channels.some((row) => row.health === 'critical')
  const hasCriticalModel = models.some((row) => row.health === 'critical')
  const hasWarningChannel = channels.some((row) => row.health === 'warning')
  const hasWarningModel = models.some((row) => row.health === 'warning')

  let overallState: OverallHealthState = 'idle'
  if (
    hasCriticalChannel ||
    hasCriticalModel ||
    (totalChannels > 0 && servingChannels === 0)
  ) {
    overallState = 'outage'
  } else if (autoDisabledChannels > 0 || hasWarningChannel || hasWarningModel) {
    overallState = 'degraded'
  } else if (totalChannels > 0 || activeModels > 0) {
    overallState = 'operational'
  }

  return {
    overallState,
    overallRate,
    avgLatencyMs,
    latencyIsProbe,
    servingChannels,
    autoDisabledChannels,
    totalChannels,
    avgTps,
    activeModels,
    totalModels,
  }
}

export function isIssueHealth(health: HealthState): boolean {
  return health === 'warning' || health === 'critical'
}

export function getHealthDotClass(health: HealthState): string {
  if (health === 'healthy') return 'bg-emerald-500'
  if (health === 'warning') return 'bg-amber-500'
  if (health === 'critical') return 'bg-red-500'
  return 'bg-muted-foreground/45'
}

export function getHealthBadgeVariant(
  health: HealthState
): 'success' | 'warning' | 'danger' | 'neutral' {
  if (health === 'healthy') return 'success'
  if (health === 'warning') return 'warning'
  if (health === 'critical') return 'danger'
  return 'neutral'
}
