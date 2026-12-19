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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { useAuthStore } from '@/stores/auth-store'

import { ChannelStatus } from '../index'

const NOW_SEC = 1796127900
const ANCHOR_HOUR = 1796126400

let client: QueryClient

function createClient() {
  return new QueryClient({
    defaultOptions: {
      queries: {
        retry: false,
      },
    },
  })
}

function renderPage() {
  client = createClient()
  client.setQueryData(STATUS_QUERY_KEY, {})
  return render(
    <QueryClientProvider client={client}>
      <ChannelStatus />
    </QueryClientProvider>
  )
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(NOW_SEC * 1000)
  window.localStorage.clear()
  useAuthStore.getState().auth.setUser({
    id: 7,
    username: 'alice',
    role: 1,
    group: 'default',
    quota: 1000,
    used_quota: 0,
    request_count: 0,
    status: 1,
    email: '',
    display_name: 'Alice',
  })
})

afterEach(() => {
  client?.clear()
  vi.useRealTimers()
  useAuthStore.setState(useAuthStore.getInitialState(), true)
})

function mockApiResponses(options: {
  channels?: unknown[]
  channelsError?: boolean
  perf?: {
    summary: {
      avg_latency_ms: number
      success_rate: number
      avg_tps: number
    } | null
    models: unknown[]
  }
  perfError?: boolean
  pricing?: {
    data: unknown[]
    vendors: unknown[]
    usable_group: Record<string, string>
  }
  onRequest?: (url: string, params?: Record<string, unknown>) => void
}) {
  return vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    const params = config?.params as Record<string, unknown> | undefined
    options.onRequest?.(url, params)
    if (url === '/api/channels/status') {
      if (options.channelsError) {
        throw new Error('channel endpoint down')
      }
      return { data: { success: true, data: options.channels ?? [] } }
    }
    if (url === '/api/perf-metrics/summary') {
      if (options.perfError) {
        throw new Error('perf endpoint down')
      }
      return {
        data: {
          success: true,
          data: options.perf ?? { summary: null, models: [] },
        },
      }
    }
    if (url === '/api/pricing') {
      return {
        data: {
          success: true,
          data: options.pricing?.data ?? [],
          vendors: options.pricing?.vendors ?? [],
          usable_group: options.pricing?.usable_group ?? { default: 'Default' },
          group_ratio: { default: 1 },
        },
      }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
}

describe('ChannelStatus page', () => {
  it('shows model heatmap and channel detail table when model traffic exists and switches tabs', async () => {
    const user = userEvent.setup()
    mockApiResponses({
      channels: [
        {
          id: 1,
          name: 'Channel #1',
          status: 1,
          response_time: 320,
          test_time: NOW_SEC - 120,
          model_count: 5,
          success_rate: 99.5,
          requests: 200,
          successes: 199,
          series: [
            {
              ts: ANCHOR_HOUR,
              success_rate: 99.5,
              avg_latency_ms: 410,
              requests: 200,
              successes: 199,
            },
          ],
        },
        {
          id: 3,
          name: 'Channel #3',
          status: 3,
          response_time: 0,
          test_time: 0,
          model_count: 2,
          success_rate: null,
        },
      ],
      perf: {
        summary: {
          avg_latency_ms: 1500,
          success_rate: 99.2,
          avg_tps: 42.5,
        },
        models: [
          {
            model_name: 'gpt-4o',
            avg_latency_ms: 1500,
            success_rate: 99.2,
            avg_tps: 42.5,
            recent_success_series: [{ ts: ANCHOR_HOUR, success_rate: 100 }],
          },
          {
            model_name: 'claude-broken',
            avg_latency_ms: 2100,
            success_rate: 50,
            avg_tps: 18,
            recent_success_series: [{ ts: ANCHOR_HOUR, success_rate: 50 }],
          },
        ],
      },
      pricing: {
        vendors: [
          { id: 1, name: 'OpenAI' },
          { id: 2, name: 'Anthropic' },
        ],
        data: [
          {
            id: 1,
            model_name: 'gpt-4o',
            vendor_id: 1,
            quota_type: 0,
            model_ratio: 1,
            completion_ratio: 1,
            enable_groups: ['default'],
          },
          {
            id: 2,
            model_name: 'claude-broken',
            vendor_id: 2,
            quota_type: 0,
            model_ratio: 1,
            completion_ratio: 1,
            enable_groups: ['default'],
          },
        ],
        usable_group: { default: 'Default' },
      },
    })

    renderPage()

    expect(await screen.findByText('gpt-4o')).toBeInTheDocument()
    expect(screen.getByText('claude-broken')).toBeInTheDocument()
    expect(screen.getByText('Channel #1')).toBeInTheDocument()
    expect(screen.getByText('Channel #3')).toBeInTheDocument()
    expect(screen.getByText('1 / 2')).toBeInTheDocument()
    expect(screen.getByText('Service disruption detected')).toBeInTheDocument()

    // Filter to issues only in the detail card hides healthy Channel #1.
    const detailFilter = screen.getByRole('group', { name: 'Detail filter' })
    await user.click(
      within(detailFilter).getByRole('button', { name: 'Issues only' })
    )
    expect(screen.queryByText('Channel #1')).not.toBeInTheDocument()
    expect(screen.getByText('Channel #3')).toBeInTheDocument()

    // Switch heatmap view to Channels so Channel #1 appears in the heatmap.
    const heatmapTabs = screen.getByRole('tablist', { name: 'Heatmap view' })
    await user.click(within(heatmapTabs).getByRole('tab', { name: /Channels/ }))
    expect(screen.getByText('Channel #1')).toBeInTheDocument()
  })

  it('defaults heatmap to channels when there is no model traffic', async () => {
    mockApiResponses({
      channels: [
        {
          id: 1,
          name: 'Channel #1',
          status: 1,
          response_time: 0,
          test_time: 0,
          success_rate: null,
        },
      ],
      perf: { summary: null, models: [] },
    })

    renderPage()

    const heatmapTabs = await screen.findByRole('tablist', {
      name: 'Heatmap view',
    })
    await waitFor(() => {
      expect(
        within(heatmapTabs).getByRole('tab', { name: /Channels/ })
      ).toHaveAttribute('aria-selected', 'true')
    })
    expect(screen.getAllByText('Channel #1').length).toBeGreaterThanOrEqual(2)
  })

  it('requests updated window and refreshes both queries on user action', async () => {
    const user = userEvent.setup()
    const requests: Array<{ url: string; params?: Record<string, unknown> }> =
      []
    mockApiResponses({
      channels: [],
      perf: { summary: null, models: [] },
      onRequest: (url, params) => requests.push({ url, params }),
    })

    renderPage()

    await waitFor(() => {
      expect(
        requests.some(
          (req) =>
            req.url === '/api/channels/status' && req.params?.hours === 24
        )
      ).toBe(true)
    })

    const rangeGroup = screen.getByRole('group', { name: 'Time range' })
    await user.click(within(rangeGroup).getByRole('button', { name: '6h' }))

    await waitFor(() => {
      expect(
        requests.some(
          (req) => req.url === '/api/channels/status' && req.params?.hours === 6
        )
      ).toBe(true)
      expect(
        requests.some(
          (req) =>
            req.url === '/api/perf-metrics/summary' && req.params?.hours === 6
        )
      ).toBe(true)
    })

    const beforeRefresh = requests.length
    await user.click(screen.getByRole('button', { name: 'Refresh' }))
    await waitFor(() => {
      expect(requests.length).toBeGreaterThanOrEqual(beforeRefresh + 2)
    })
  })

  it('keeps channel status visible with a notice when perf metrics fail', async () => {
    mockApiResponses({
      channels: [
        {
          id: 2,
          name: 'Channel #2',
          status: 1,
          response_time: 240,
          test_time: NOW_SEC - 60,
          success_rate: 100,
        },
      ],
      perfError: true,
    })

    renderPage()

    expect(
      await screen.findByText(
        'Model metrics unavailable; showing channel status only.'
      )
    ).toBeInTheDocument()
    expect(screen.getAllByText('Channel #2').length).toBeGreaterThanOrEqual(1)
  })

  it('renders error state and retries when channel status query fails', async () => {
    const user = userEvent.setup()
    let fail = true
    vi.spyOn(api, 'get').mockImplementation(async (url) => {
      if (url === '/api/channels/status') {
        if (fail) throw new Error('boom')
        return {
          data: {
            success: true,
            data: [
              {
                id: 5,
                name: 'Channel #5',
                status: 1,
                response_time: 120,
                test_time: 0,
                success_rate: 100,
              },
            ],
          },
        }
      }
      if (url === '/api/perf-metrics/summary') {
        return { data: { success: true, data: { summary: null, models: [] } } }
      }
      return {
        data: {
          success: true,
          data: [],
          vendors: [],
          usable_group: { default: 'Default' },
          group_ratio: { default: 1 },
        },
      }
    })

    renderPage()

    const retryButton = await screen.findByRole('button', { name: 'Retry' })
    fail = false
    await user.click(retryButton)
    expect(
      (await screen.findAllByText('Channel #5')).length
    ).toBeGreaterThanOrEqual(1)
  })

  it('filters by search query and resets filters via Clear filters button', async () => {
    const user = userEvent.setup()
    mockApiResponses({
      channels: [],
      perf: {
        summary: { avg_latency_ms: 900, success_rate: 100, avg_tps: 30 },
        models: [
          {
            model_name: 'gpt-4o',
            avg_latency_ms: 900,
            success_rate: 100,
            avg_tps: 30,
          },
          {
            model_name: 'deepseek-r1',
            avg_latency_ms: 1100,
            success_rate: 100,
            avg_tps: 25,
          },
        ],
      },
    })

    renderPage()

    expect(await screen.findByText('gpt-4o')).toBeInTheDocument()
    const input = screen.getByRole('searchbox', {
      name: 'Search channel or model...',
    })
    await user.type(input, 'deepseek')

    expect(screen.queryByText('gpt-4o')).not.toBeInTheDocument()
    expect(screen.getByText('deepseek-r1')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Clear filters' }))
    expect(screen.getByText('gpt-4o')).toBeInTheDocument()
  })

  it('caps the heatmap at 20 rows and expands on demand', async () => {
    const user = userEvent.setup()
    const models = Array.from({ length: 24 }, (_, idx) => ({
      model_name: `model-${String(idx + 1).padStart(2, '0')}`,
      avg_latency_ms: 500,
      success_rate: 100,
      avg_tps: 20,
    }))
    mockApiResponses({
      channels: [],
      perf: {
        summary: { avg_latency_ms: 500, success_rate: 100, avg_tps: 20 },
        models,
      },
    })

    renderPage()

    expect(await screen.findByText('model-01')).toBeInTheDocument()
    expect(screen.queryByText('model-24')).not.toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: /Show all/ }))
    expect(screen.getByText('model-24')).toBeInTheDocument()

    await user.click(screen.getByRole('button', { name: 'Show less' }))
    expect(screen.queryByText('model-24')).not.toBeInTheDocument()
  })

  it('describes empty channel and model views without referring to an account group', async () => {
    const user = userEvent.setup()
    mockApiResponses({})
    renderPage()

    expect(await screen.findAllByText('channelStatus.empty')).toHaveLength(2)
    for (const name of ['Heatmap view', 'Detail view']) {
      const tabs = screen.getByRole('tablist', { name })
      await user.click(within(tabs).getByRole('tab', { name: /Models/ }))
    }
    expect(screen.getAllByText('No models available')).toHaveLength(2)
  })

  it('uses the only available group without labeling filters or channel rows with it', async () => {
    useAuthStore.getState().auth.setUser({
      id: 7,
      username: 'alice',
      role: 1,
      group: 'svip',
    })
    const get = mockApiResponses({
      channels: [{ id: 1, name: 'Channel #1', status: 1, model_count: 0 }],
      pricing: { data: [], vendors: [], usable_group: { svip: 'SVIP' } },
    })

    renderPage()

    expect(await screen.findAllByText('Channel #1')).toHaveLength(2)
    expect(screen.queryByRole('combobox', { name: 'Group' })).toBeNull()
    expect(screen.queryAllByText(/svip/i)).toHaveLength(0)
    expect(get).toHaveBeenCalledWith(
      '/api/channels/status',
      expect.objectContaining({ params: { group: 'svip', hours: 24 } })
    )
  })

  it('switches detail view to models and shows group switcher when multiple groups are usable', async () => {
    const user = userEvent.setup()
    const requests: Array<{ url: string; params?: Record<string, unknown> }> =
      []
    mockApiResponses({
      channels: [
        {
          id: 1,
          name: 'Channel #1',
          status: 1,
          response_time: 180,
          test_time: 0,
          success_rate: 100,
        },
      ],
      perf: {
        summary: { avg_latency_ms: 800, success_rate: 100, avg_tps: 35 },
        models: [
          {
            model_name: 'gpt-4o',
            avg_latency_ms: 800,
            success_rate: 100,
            avg_tps: 35,
            recent_success_series: [{ ts: ANCHOR_HOUR, success_rate: 100 }],
          },
        ],
      },
      pricing: {
        vendors: [{ id: 1, name: 'OpenAI' }],
        data: [
          {
            id: 1,
            model_name: 'gpt-4o',
            vendor_id: 1,
            quota_type: 0,
            model_ratio: 1,
            completion_ratio: 1,
            enable_groups: ['default', 'vip'],
          },
          {
            id: 2,
            model_name: 'gpt-idle',
            vendor_id: 1,
            quota_type: 0,
            model_ratio: 1,
            completion_ratio: 1,
            enable_groups: ['default'],
          },
        ],
        usable_group: { default: 'Default', vip: 'VIP' },
      },
      onRequest: (url, params) => requests.push({ url, params }),
    })

    renderPage()

    expect(await screen.findByText('gpt-idle')).toBeInTheDocument()
    expect(
      screen.getByRole('group', { name: 'gpt-4o Availability heatmap' })
    ).toBeInTheDocument()

    const detailTabs = screen.getByRole('tablist', { name: 'Detail view' })
    await user.click(within(detailTabs).getByRole('tab', { name: /Models/ }))
    expect(screen.getAllByText('gpt-idle').length).toBeGreaterThanOrEqual(2)

    const groupTrigger = screen.getByRole('combobox', { name: 'Group' })
    await user.click(groupTrigger)
    await user.click(await screen.findByRole('option', { name: /vip/i }))

    await waitFor(() => {
      expect(
        requests.some(
          (req) =>
            req.url === '/api/channels/status' && req.params?.group === 'vip'
        )
      ).toBe(true)
      expect(
        requests.some(
          (req) =>
            req.url === '/api/perf-metrics/summary' &&
            req.params?.group === 'vip'
        )
      ).toBe(true)
    })
  })
})
