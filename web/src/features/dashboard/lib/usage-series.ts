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
import type { QuotaDataItem } from '../types'

export type UsageRangeDays = 1 | 7 | 30
export type UsageBucket = 'hour' | 'day'

export const USAGE_RANGE_OPTIONS = [1, 7, 30] as const

export interface UsageWindow {
  bucket: UsageBucket
  start_timestamp: number
  end_timestamp: number
}

/** One bucket of the trend series; `timestamp` is the bucket start in seconds. */
export interface UsageSeriesPoint {
  timestamp: number
  quota: number
  count: number
  tokens: number
}

export interface UsageTotals {
  quota: number
  count: number
  tokens: number
  cacheReadTokens: number
  cacheCreationTokens: number
}

export type GreetingKey = 'Good morning' | 'Good afternoon' | 'Good evening'

const EMPTY_TOTALS: UsageTotals = {
  quota: 0,
  count: 0,
  tokens: 0,
  cacheReadTokens: 0,
  cacheCreationTokens: 0,
}

function getBucketStart(timestampSec: number, bucket: UsageBucket): number {
  const date = new Date(timestampSec * 1000)
  if (bucket === 'hour') {
    date.setMinutes(0, 0, 0)
  } else {
    date.setHours(0, 0, 0, 0)
  }
  return Math.floor(date.getTime() / 1000)
}

/**
 * Window covering the given number of complete periods before the current
 * one, plus the current (still running) period: the last 24 hours, or the
 * last 7 / 30 days up to and including today. Day-based windows start on
 * local midnight and are stepped by calendar days so DST shifts stay aligned.
 */
export function getUsageWindow(
  days: UsageRangeDays,
  nowSec: number = Math.floor(Date.now() / 1000)
): UsageWindow {
  const bucket: UsageBucket = days === 1 ? 'hour' : 'day'
  const start = new Date(getBucketStart(nowSec, bucket) * 1000)
  if (bucket === 'hour') {
    start.setHours(start.getHours() - days * 24)
  } else {
    start.setDate(start.getDate() - days)
  }
  return {
    bucket,
    start_timestamp: Math.floor(start.getTime() / 1000),
    end_timestamp: nowSec,
  }
}

/** Local midnight of the first day of the month, up to `nowSec`. */
export function getMonthToDateWindow(
  nowSec: number = Math.floor(Date.now() / 1000)
): { start_timestamp: number; end_timestamp: number } {
  const start = new Date(nowSec * 1000)
  start.setDate(1)
  start.setHours(0, 0, 0, 0)
  return {
    start_timestamp: Math.floor(start.getTime() / 1000),
    end_timestamp: nowSec,
  }
}

function listBucketStarts(
  first: number,
  last: number,
  bucket: UsageBucket
): number[] {
  const starts: number[] = []
  const cursor = new Date(first * 1000)
  while (Math.floor(cursor.getTime() / 1000) <= last) {
    starts.push(Math.floor(cursor.getTime() / 1000))
    if (bucket === 'hour') {
      cursor.setHours(cursor.getHours() + 1)
    } else {
      cursor.setDate(cursor.getDate() + 1)
    }
  }
  return starts
}

/**
 * Folds raw `/api/data/self` rows (one per model and hour) into one point per
 * bucket. Every bucket of the window gets a point, so quiet periods are
 * explicit zeros instead of gaps in the trend line.
 */
export function buildUsageSeries(
  points: readonly QuotaDataItem[],
  window: UsageWindow
): UsageSeriesPoint[] {
  const first = getBucketStart(window.start_timestamp, window.bucket)
  const last = getBucketStart(window.end_timestamp, window.bucket)
  const byStart = new Map<number, UsageSeriesPoint>(
    listBucketStarts(first, last, window.bucket).map((timestamp) => [
      timestamp,
      { timestamp, quota: 0, count: 0, tokens: 0 },
    ])
  )

  for (const point of points) {
    const target = byStart.get(
      getBucketStart(Number(point.created_at) || 0, window.bucket)
    )
    if (!target) continue
    target.quota += Number(point.quota) || 0
    target.count += Number(point.count) || 0
    target.tokens += Number(point.token_used) || 0
  }

  return [...byStart.values()]
}

export function sumUsage(points: readonly QuotaDataItem[]): UsageTotals {
  return points.reduce<UsageTotals>(
    (total, point) => ({
      quota: total.quota + (Number(point.quota) || 0),
      count: total.count + (Number(point.count) || 0),
      tokens: total.tokens + (Number(point.token_used) || 0),
      cacheReadTokens:
        total.cacheReadTokens + (Number(point.cache_read_tokens) || 0),
      cacheCreationTokens:
        total.cacheCreationTokens + (Number(point.cache_creation_tokens) || 0),
    }),
    EMPTY_TOTALS
  )
}

export function getGreetingKey(date: Date): GreetingKey {
  const hour = date.getHours()
  if (hour < 12) return 'Good morning'
  if (hour < 18) return 'Good afternoon'
  return 'Good evening'
}

/** Fixed `HH:mm` / `MM-dd` labels so the axis looks the same in every locale. */
export function formatBucketLabel(
  timestampSec: number,
  bucket: UsageBucket
): string {
  const date = new Date(timestampSec * 1000)
  const twoDigit = (value: number) => String(value).padStart(2, '0')
  if (bucket === 'hour') return `${twoDigit(date.getHours())}:00`
  return `${twoDigit(date.getMonth() + 1)}-${twoDigit(date.getDate())}`
}

/**
 * Axis labels for the trend series. A 24-hour window crosses midnight, so
 * `15:00` would otherwise appear twice and the band axis would merge the two
 * buckets into one category (drawing a stray segment across the chart). The
 * first bucket and each midnight bucket carry their date as well, which keeps
 * every label unique without repeating dates on every tick.
 */
export function buildUsageAxisLabels(
  series: readonly { timestamp: number }[],
  bucket: UsageBucket
): string[] {
  return series.map((point, index) => {
    if (bucket === 'day') return formatBucketLabel(point.timestamp, 'day')
    const label = formatBucketLabel(point.timestamp, 'hour')
    const startsANewDay =
      index === 0 || new Date(point.timestamp * 1000).getHours() === 0
    if (!startsANewDay) return label
    return `${formatBucketLabel(point.timestamp, 'day')} ${label}`
  })
}
