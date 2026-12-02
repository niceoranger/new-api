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
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import type { QuotaDataItem } from '../../types'
import {
  buildUsageAxisLabels,
  buildUsageSeries,
  formatBucketLabel,
  getGreetingKey,
  getMonthToDateWindow,
  getUsageWindow,
  sumUsage,
} from '../usage-series'

// Wednesday 2 December 2026, 14:30 local time.
const NOW = new Date(2026, 11, 2, 14, 30, 0)
const NOW_SEC = Math.floor(NOW.getTime() / 1000)
const HOUR = 3600

function at(year: number, month: number, day: number, hour = 0): number {
  return Math.floor(new Date(year, month, day, hour).getTime() / 1000)
}

function row(created_at: number, patch: Partial<QuotaDataItem> = {}) {
  return {
    model_name: 'gpt-test',
    created_at,
    quota: 10,
    count: 2,
    token_used: 100,
    ...patch,
  }
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(NOW)
})

afterEach(() => {
  vi.useRealTimers()
})

describe('getUsageWindow', () => {
  it('covers the 24 hours before the current hour for the 1-day range', () => {
    const window = getUsageWindow(1)

    expect(window.bucket).toBe('hour')
    expect(window.start_timestamp).toBe(at(2026, 11, 1, 14))
    expect(window.end_timestamp).toBe(NOW_SEC)
  })

  it('starts the 7-day range on local midnight seven days ago', () => {
    const window = getUsageWindow(7)

    expect(window.bucket).toBe('day')
    expect(window.start_timestamp).toBe(at(2026, 10, 25))
    expect(window.end_timestamp).toBe(NOW_SEC)
  })

  it('spans 31 daily buckets for the 30-day range', () => {
    const window = getUsageWindow(30)
    const series = buildUsageSeries([], window)

    expect(window.start_timestamp).toBe(at(2026, 10, 2))
    expect(series).toHaveLength(31)
  })

  it('returns the first day of the month at midnight for month to date', () => {
    expect(getMonthToDateWindow()).toEqual({
      start_timestamp: at(2026, 11, 1),
      end_timestamp: NOW_SEC,
    })
  })
})

describe('buildUsageSeries', () => {
  it('creates one point per hour, oldest first, and folds same-hour rows', () => {
    const window = getUsageWindow(1)
    const currentHour = at(2026, 11, 2, 14)

    const series = buildUsageSeries(
      [
        row(currentHour - 2 * HOUR, { model_name: 'a' }),
        row(currentHour - 2 * HOUR, { model_name: 'b', quota: 5, count: 1 }),
        row(currentHour, { quota: 3, count: 1, token_used: 30 }),
      ],
      window
    )

    expect(series).toHaveLength(25)
    expect(series[0].timestamp).toBe(at(2026, 11, 1, 14))
    expect(series.at(-1)).toEqual({
      timestamp: currentHour,
      quota: 3,
      count: 1,
      tokens: 30,
    })
    expect(series[22]).toEqual({
      timestamp: currentHour - 2 * HOUR,
      quota: 15,
      count: 3,
      tokens: 200,
    })
    // Hours without rows are explicit zeros rather than missing points.
    expect(series[10]).toEqual({
      timestamp: at(2026, 11, 2, 0),
      quota: 0,
      count: 0,
      tokens: 0,
    })
  })

  it('drops rows that fall outside the window', () => {
    const window = getUsageWindow(1)
    const beforeWindow = window.start_timestamp - HOUR

    const series = buildUsageSeries(
      [row(beforeWindow), row(NOW_SEC + HOUR)],
      window
    )

    expect(series.every((point) => point.quota === 0)).toBe(true)
  })

  it('groups hourly rows into calendar days for the 7-day range', () => {
    const window = getUsageWindow(7)

    const series = buildUsageSeries(
      [
        row(at(2026, 10, 25, 9)),
        row(at(2026, 10, 25, 21), { quota: 20, count: 5 }),
        row(at(2026, 11, 2, 8), { quota: 7, count: 1, token_used: 70 }),
      ],
      window
    )

    expect(series.map((point) => point.timestamp)).toEqual([
      at(2026, 10, 25),
      at(2026, 10, 26),
      at(2026, 10, 27),
      at(2026, 10, 28),
      at(2026, 10, 29),
      at(2026, 10, 30),
      at(2026, 11, 1),
      at(2026, 11, 2),
    ])
    expect(series[0]).toEqual({
      timestamp: at(2026, 10, 25),
      quota: 30,
      count: 7,
      tokens: 200,
    })
    expect(series.at(-1)).toEqual({
      timestamp: at(2026, 11, 2),
      quota: 7,
      count: 1,
      tokens: 70,
    })
    expect(series[3].quota).toBe(0)
  })
})

describe('sumUsage', () => {
  it('adds quota, requests and every token kind across rows', () => {
    expect(
      sumUsage([
        row(0, {
          quota: 1,
          count: 2,
          token_used: 3,
          cache_read_tokens: 4,
          cache_creation_tokens: 5,
        }),
        row(0, {
          quota: 10,
          count: 20,
          token_used: 30,
          cache_read_tokens: 40,
          cache_creation_tokens: 50,
        }),
      ])
    ).toEqual({
      quota: 11,
      count: 22,
      tokens: 33,
      cacheReadTokens: 44,
      cacheCreationTokens: 55,
    })
  })

  it('treats missing and non-numeric fields as zero', () => {
    expect(
      sumUsage([
        { created_at: 0 },
        row(0, { quota: Number.NaN, count: undefined }),
      ])
    ).toEqual({
      quota: 0,
      count: 0,
      tokens: 100,
      cacheReadTokens: 0,
      cacheCreationTokens: 0,
    })
  })
})

describe('getGreetingKey', () => {
  it.each([
    [0, 'Good morning'],
    [11, 'Good morning'],
    [12, 'Good afternoon'],
    [17, 'Good afternoon'],
    [18, 'Good evening'],
    [23, 'Good evening'],
  ] as const)('greets hour %i with %s', (hour, expected) => {
    expect(getGreetingKey(new Date(2026, 11, 2, hour, 15))).toBe(expected)
  })
})

describe('formatBucketLabel', () => {
  it('labels hourly buckets with the local hour and daily buckets by date', () => {
    const timestamp = at(2026, 10, 5, 9)

    expect(formatBucketLabel(timestamp, 'hour')).toBe('09:00')
    expect(formatBucketLabel(timestamp, 'day')).toBe('11-05')
  })
})

describe('buildUsageAxisLabels', () => {
  it('keeps every hourly label unique across midnight', () => {
    const series = buildUsageSeries([], getUsageWindow(1))

    const labels = buildUsageAxisLabels(series, 'hour')

    expect(labels).toHaveLength(25)
    expect(new Set(labels).size).toBe(25)
    expect(labels.at(0)).toBe(
      `${formatBucketLabel(series[0].timestamp, 'day')} 14:00`
    )
    expect(labels.at(-1)).toBe('14:00')
    expect(labels).toContain(
      `${formatBucketLabel(at(2026, 11, 2, 0), 'day')} 00:00`
    )
    expect(labels).toContain('23:00')
  })

  it('leaves the daily labels as plain dates', () => {
    const series = buildUsageSeries([], getUsageWindow(7))

    expect(buildUsageAxisLabels(series, 'day')).toEqual(
      series.map((point) => formatBucketLabel(point.timestamp, 'day'))
    )
  })
})

describe('calendar-day stepping', () => {
  const originalTz = process.env.TZ

  afterEach(() => {
    process.env.TZ = originalTz
  })

  it('keeps one bucket per calendar day when a day in the window is short', () => {
    // America/New_York starts daylight saving on 8 March 2026, so that day
    // is only 23 hours long. Stepping by 24h would split or merge a bucket.
    process.env.TZ = 'America/New_York'
    vi.setSystemTime(new Date(2026, 2, 10, 9, 0, 0))
    const window = getUsageWindow(7)

    const series = buildUsageSeries([], window)

    expect(series).toHaveLength(8)
    expect(series[0].timestamp).toBe(at(2026, 2, 3))
    expect(series.at(-1)?.timestamp).toBe(at(2026, 2, 10))
    for (const point of series) {
      expect(new Date(point.timestamp * 1000).getHours()).toBe(0)
    }
  })
})
