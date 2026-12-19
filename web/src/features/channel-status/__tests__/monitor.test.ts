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
import { describe, expect, it } from 'vitest'

import type { PerfModelSummary } from '@/features/performance-metrics/types'
import type { PricingModel } from '@/features/pricing/types'

import {
  buildChannelMonitorRows,
  buildChannelSlots,
  buildModelMonitorRows,
  buildModelSlots,
  computeStatusSummary,
  filterChannelRows,
  filterModelRows,
} from '../lib/monitor'
import type { ChannelHealth } from '../types'

// Fixed anchor aligned slightly past 12:00 UTC on 2026-12-01.
const HOUR = 3600
const ANCHOR_HOUR = 1796126400
const NOW_SEC = ANCHOR_HOUR + 1500

function makePricingModel(
  modelName: string,
  vendorName: string,
  enableGroups: string[]
): PricingModel {
  return {
    id: 1,
    model_name: modelName,
    vendor_name: vendorName,
    quota_type: 0,
    model_ratio: 1,
    completion_ratio: 1,
    enable_groups: enableGroups,
  }
}

describe('channel-status monitor helpers', () => {
  it('maps channel series buckets onto fixed 24h slots and ignores out-of-window points', () => {
    const slots = buildChannelSlots(
      [
        { ts: ANCHOR_HOUR - 30 * HOUR, success_rate: 10 },
        {
          ts: ANCHOR_HOUR - 2 * HOUR,
          success_rate: 85.5,
          avg_latency_ms: 420,
          requests: 20,
          successes: 17,
        },
        { ts: ANCHOR_HOUR, success_rate: 100, requests: 5, successes: 5 },
      ],
      NOW_SEC,
      24
    )

    expect(slots).toHaveLength(24)
    expect(slots.filter((slot) => slot.hasData)).toHaveLength(2)
    expect(slots[21]).toMatchObject({
      hasData: true,
      successRate: 85.5,
      avgLatencyMs: 420,
      requests: 20,
      successes: 17,
    })
    expect(slots[23]).toMatchObject({
      hasData: true,
      successRate: 100,
    })
    expect(slots[0].hasData).toBe(false)
  })

  it('uses 15-minute slots for channels and 1-hour slots for models in the 6h window', () => {
    expect(buildChannelSlots([], NOW_SEC, 6)).toHaveLength(24)
    expect(buildModelSlots([], NOW_SEC, 6)).toHaveLength(6)
  })

  it('rolls hourly model points into 3-hour averaged slots for the 72h window', () => {
    const step = 3 * HOUR
    const currentBucket = NOW_SEC - (NOW_SEC % step)
    const slots = buildModelSlots(
      [
        { ts: currentBucket, success_rate: 80 },
        { ts: currentBucket + HOUR, success_rate: 100 },
      ],
      NOW_SEC,
      72
    )

    expect(slots).toHaveLength(24)
    expect(slots[23]).toMatchObject({
      hasData: true,
      successRate: 90,
    })
  })

  it('merges perf metrics with pricing metadata and appends only idle models in the selected group', () => {
    const perfModels: PerfModelSummary[] = [
      {
        model_name: 'gpt-4o',
        avg_latency_ms: 1200,
        success_rate: 99.5,
        avg_tps: 45,
        recent_success_series: [{ ts: ANCHOR_HOUR, success_rate: 100 }],
      },
    ]
    const pricingModels: PricingModel[] = [
      makePricingModel('gpt-4o', 'OpenAI', ['default', 'vip']),
      makePricingModel('claude-sonnet', 'Anthropic', ['default']),
      makePricingModel('vip-only', 'Anthropic', ['vip']),
    ]

    const rows = buildModelMonitorRows(
      perfModels,
      pricingModels,
      'default',
      NOW_SEC,
      24
    )

    expect(rows.map((row) => row.modelName)).toEqual([
      'gpt-4o',
      'claude-sonnet',
    ])
    expect(rows[0]).toMatchObject({
      vendorName: 'OpenAI',
      health: 'healthy',
      hasData: true,
      activeSlots: 1,
    })
    expect(rows[1]).toMatchObject({
      vendorName: 'Anthropic',
      health: 'unknown',
      hasData: false,
      successRate: null,
    })
  })

  it('filters and sorts channel and model rows while keeping null metrics last', () => {
    const channels: ChannelHealth[] = [
      {
        id: 1,
        name: 'Channel #1',
        status: 1,
        response_time: 500,
        test_time: 0,
        success_rate: null,
      },
      {
        id: 2,
        name: 'Channel #2',
        status: 1,
        response_time: 200,
        test_time: 0,
        success_rate: 98,
        avg_latency_ms: 150,
      },
      {
        id: 3,
        name: 'Channel #3',
        status: 3,
        response_time: 900,
        test_time: 0,
        success_rate: 99,
      },
    ]
    const channelRows = buildChannelMonitorRows(channels, NOW_SEC, 24)
    expect(channelRows[2].health).toBe('warning')

    const byLatency = filterChannelRows(channelRows, {
      search: '',
      health: 'all',
      sort: 'latency_asc',
    })
    expect(byLatency.map((row) => row.name)).toEqual([
      'Channel #2',
      'Channel #1',
      'Channel #3',
    ])

    const byRate = filterChannelRows(channelRows, {
      search: '',
      health: 'all',
      sort: 'rate_asc',
    })
    expect(byRate.map((row) => row.name)).toEqual([
      'Channel #2',
      'Channel #3',
      'Channel #1',
    ])

    const models = buildModelMonitorRows(
      [
        {
          model_name: 'gpt-4o',
          avg_latency_ms: 800,
          success_rate: 99,
          avg_tps: 40,
        },
        {
          model_name: 'gemini-pro',
          avg_latency_ms: 400,
          success_rate: 60,
          avg_tps: 60,
        },
      ],
      [
        makePricingModel('gpt-4o', 'OpenAI', ['default']),
        makePricingModel('gemini-pro', 'Google', ['default']),
      ],
      'default',
      NOW_SEC,
      24
    )
    const googleIssues = filterModelRows(models, {
      search: 'gemini',
      vendor: 'Google',
      health: 'critical',
      sort: 'default',
    })
    expect(googleIssues.map((row) => row.modelName)).toEqual(['gemini-pro'])
  })

  it('falls back to channel metrics and marks overall state degraded or outage accurately', () => {
    const channelRows = buildChannelMonitorRows(
      [
        {
          id: 1,
          name: 'Channel #1',
          status: 1,
          response_time: 300,
          test_time: 0,
          success_rate: 96,
        },
        {
          id: 2,
          name: 'Channel #2',
          status: 3,
          response_time: 500,
          test_time: 0,
          success_rate: null,
        },
      ],
      NOW_SEC,
      24
    )

    const summary = computeStatusSummary(channelRows, null, [])
    expect(summary).toMatchObject({
      overallState: 'degraded',
      overallRate: 96,
      avgLatencyMs: 400,
      latencyIsProbe: true,
      servingChannels: 1,
      autoDisabledChannels: 1,
      totalChannels: 2,
      avgTps: 0,
    })

    const outageRows = buildChannelMonitorRows(
      [
        {
          id: 1,
          name: 'Channel #1',
          status: 3,
          response_time: 0,
          test_time: 0,
          success_rate: 0,
        },
      ],
      NOW_SEC,
      24
    )
    expect(computeStatusSummary(outageRows, null, []).overallState).toBe(
      'outage'
    )
    expect(computeStatusSummary([], null, []).overallState).toBe('idle')
  })
})
