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
import dayjs from 'dayjs'

import type {
  FlowQuotaDataItem,
  QuotaDataItem,
} from '@/features/dashboard/types'
import type { TimeGranularity } from '@/lib/time'

export type BreakdownDimension = 'model' | 'group' | 'token' | 'channel'
export type BreakdownMetric = 'tokens' | 'quota'
export interface UsageShare {
  id: string
  name: string
  count: number
  tokens: number
  quota: number
}

// Keep the ring and its table in the same order, including the long tail.
export function usageShares(
  rows: FlowQuotaDataItem[],
  dimension: BreakdownDimension,
  metric: BreakdownMetric,
  otherLabel: string
): UsageShare[] {
  const totals = new Map<string, UsageShare>()
  for (const row of rows) {
    let name: string | undefined
    let key: string | number | undefined
    switch (dimension) {
      case 'model':
        name = row.model_name
        break
      case 'group':
        name = row.use_group
        break
      case 'token':
        name = row.token_name
        key = row.token_id
        break
      case 'channel':
        name = row.channel_name
        key = row.channel_id
        break
    }
    const id = `${dimension}:${key || name || ''}`
    const item = totals.get(id) ?? {
      id,
      name: name || (key ? `#${key}` : ''),
      count: 0,
      tokens: 0,
      quota: 0,
    }
    item.count += Number(row.count) || 0
    item.tokens += Number(row.token_used) || 0
    item.quota += Number(row.quota) || 0
    totals.set(id, item)
  }
  const sorted = [...totals.values()].sort(
    (a, b) => b[metric] - a[metric] || b.count - a.count
  )
  if (sorted.length <= 8) return sorted
  const other = { id: 'other', name: otherLabel, count: 0, tokens: 0, quota: 0 }
  for (const item of sorted.splice(7)) {
    other.count += item.count
    other.tokens += item.tokens
    other.quota += item.quota
  }
  return [...sorted, other]
}

// Quota rows are hourly. Align weeks to the start of the selected range,
// rather than treating every date as the start of a new seven-day interval.
export function groupUsageWeeks(
  rows: QuotaDataItem[],
  start: number
): QuotaDataItem[] {
  const first = dayjs.unix(start).startOf('day')
  return rows.map((row) => {
    const days = dayjs.unix(row.created_at).startOf('day').diff(first, 'day')
    return {
      ...row,
      created_at: first.add(Math.floor(days / 7) * 7, 'day').unix(),
    }
  })
}

export function tokenTrend(
  rows: QuotaDataItem[],
  granularity: TimeGranularity
) {
  const points = new Map<
    number,
    { timestamp: number; tokens: number; read: number; write: number }
  >()
  for (const row of rows) {
    const timestamp = dayjs
      .unix(row.created_at)
      .startOf(granularity === 'hour' ? 'hour' : 'day')
      .unix()
    const point = points.get(timestamp) ?? {
      timestamp,
      tokens: 0,
      read: 0,
      write: 0,
    }
    point.tokens += Number(row.token_used) || 0
    point.read += Number(row.cache_read_tokens) || 0
    point.write += Number(row.cache_creation_tokens) || 0
    points.set(timestamp, point)
  }
  return [...points.values()].sort((a, b) => a.timestamp - b.timestamp)
}
