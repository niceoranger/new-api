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
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { VChart } from '@visactor/react-vchart'
import { useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { ThemeProvider } from '@/context/theme-provider'
import { getFlowQuotaDates, getUserQuotaDates } from '@/features/dashboard/api'
import { DEFAULT_DASHBOARD_CHART_PREFERENCES } from '@/features/dashboard/constants'
import {
  groupUsageWeeks,
  tokenTrend,
  usageShares,
} from '@/features/dashboard/lib/usage-breakdown'
import type {
  DashboardFilters,
  FlowQuotaDataItem,
  QuotaDataItem,
} from '@/features/dashboard/types'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { ModelUsage } from '../model-usage'

vi.mock('@visactor/react-vchart', () => ({ VChart: vi.fn(() => null) }))
vi.mock('@/hooks/use-sidebar-config', () => ({
  useIsSidebarModuleVisible: () => false,
}))
vi.mock('@/features/dashboard/api', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/features/dashboard/api')>()),
  getUserQuotaDates: vi.fn(),
  getFlowQuotaDates: vi.fn(),
}))

const NOW = new Date(2026, 11, 18, 12, 0, 0)
const NOW_SEC = Math.floor(NOW.getTime() / 1000)

const rows: QuotaDataItem[] = [
  {
    created_at: NOW_SEC - 120,
    model_name: 'model-b',
    token_used: 200,
    cache_read_tokens: 40,
    cache_creation_tokens: 7,
    count: 2,
    quota: 500000,
  },
  {
    created_at: NOW_SEC - 60,
    model_name: 'model-a',
    token_used: 50,
    cache_read_tokens: 10,
    cache_creation_tokens: 3,
    count: 1,
    quota: 1500000,
  },
]

const flowRows: FlowQuotaDataItem[] = rows.map((row, index) => ({
  model_name: row.model_name,
  use_group: index === 0 ? 'standard' : 'pro',
  token_id: index + 1,
  token_name: index === 0 ? 'staging' : 'production',
  channel_id: index + 1,
  channel_name: index === 0 ? 'primary' : 'backup',
  token_used: row.token_used,
  count: row.count,
  quota: row.quota,
}))

function DashboardHarness(props: {
  initialFilters: DashboardFilters
  changes?: DashboardFilters[]
}) {
  const [filters, setFilters] = useState(props.initialFilters)
  return (
    <ModelUsage
      filters={filters}
      preferences={DEFAULT_DASHBOARD_CHART_PREFERENCES}
      onFilterChange={(next) => {
        props.changes?.push(next)
        setFilters(next)
      }}
    />
  )
}

function renderDashboard(
  filters: DashboardFilters,
  changes?: DashboardFilters[]
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <ThemeProvider defaultTheme='light'>
        <DashboardHarness initialFilters={filters} changes={changes} />
      </ThemeProvider>
    </QueryClientProvider>
  )
  return client
}

let client: QueryClient
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(NOW)
  vi.mocked(VChart).mockClear()
  vi.mocked(getUserQuotaDates).mockReset().mockResolvedValue({
    success: true,
    data: rows,
  })
  vi.mocked(getFlowQuotaDates).mockReset().mockResolvedValue({
    success: true,
    data: flowRows,
  })
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
  useAuthStore.getState().auth.setUser({
    id: 42,
    username: 'alice',
    role: ROLE.USER,
  })
})

afterEach(() => {
  cleanup()
  client?.clear()
  vi.useRealTimers()
  useAuthStore.setState(useAuthStore.getInitialState(), true)
})

const defaultStart = new Date(NOW.getTime() - 24 * 3600 * 1000)
const defaultStartSec = Math.floor(defaultStart.getTime() / 1000)
const defaultFilters: DashboardFilters = {
  start_timestamp: defaultStart,
  end_timestamp: NOW,
  time_granularity: 'hour',
}

describe('dashboard usage calculations', () => {
  it('sorts shares by the selected metric and preserves totals in the tail', () => {
    const items = Array.from({ length: 9 }, (_, i) => ({
      model_name: `model-${i}`,
      token_used: i + 1,
      count: 1,
      quota: 100 - i,
    }))
    items.push({ model_name: 'model-8', token_used: 100, count: 2, quota: 200 })
    const byTokens = usageShares(items, 'model', 'tokens', 'Other')
    expect(byTokens).toHaveLength(8)
    expect(byTokens[0]).toMatchObject({
      name: 'model-8',
      tokens: 109,
      count: 3,
    })
    expect(byTokens.at(-1)).toMatchObject({
      name: 'Other',
      tokens: 1 + 2,
      count: 2,
      quota: 100 + 99,
    })
    expect(byTokens.reduce((sum, item) => sum + item.tokens, 0)).toBe(
      items.reduce((sum, item) => sum + item.token_used, 0)
    )
    expect(usageShares(items, 'model', 'quota', 'Other')[0].name).toBe(
      'model-8'
    )
  })

  it('keeps identities and labels for each breakdown dimension', () => {
    const keys = new Map(
      (['model', 'group', 'token', 'channel'] as const).map((dimension) => [
        dimension,
        usageShares(flowRows, dimension, 'tokens', 'Other').map(
          (item) => item.name
        ),
      ])
    )
    expect(keys.get('model')).toEqual(['model-b', 'model-a'])
    expect(keys.get('group')).toEqual(['standard', 'pro'])
    expect(keys.get('token')).toEqual(['staging', 'production'])
    expect(keys.get('channel')).toEqual(['primary', 'backup'])
  })

  it('aligns seven-day buckets to the selected range and sums cache counters', () => {
    const start = Math.floor(new Date(2026, 10, 1).getTime() / 1000)
    const weeks = groupUsageWeeks(
      [
        { created_at: start, model_name: 'a' },
        { created_at: start + 6 * 86400, model_name: 'b' },
        { created_at: start + 7 * 86400, model_name: 'c' },
      ],
      start
    )
    expect(weeks.map((row) => row.created_at)).toEqual([
      start,
      start,
      start + 7 * 86400,
    ])
    expect(
      tokenTrend(
        [
          {
            created_at: NOW_SEC,
            model_name: 'a',
            token_used: 4,
            cache_read_tokens: 3,
          },
          {
            created_at: NOW_SEC,
            model_name: 'b',
            token_used: 6,
            cache_read_tokens: 5,
            cache_creation_tokens: 2,
          },
          { created_at: NOW_SEC - 3600, model_name: 'a', token_used: 1 },
        ],
        'hour'
      )
    ).toEqual([
      { timestamp: NOW_SEC - 3600, tokens: 1, read: 0, write: 0 },
      { timestamp: NOW_SEC, tokens: 10, read: 8, write: 2 },
    ])
  })
})

describe('model usage dashboard', () => {
  it('renders period totals and switches range, granularity and ranking together', async () => {
    const user = userEvent.setup()
    const changes: DashboardFilters[] = []
    client = renderDashboard(defaultFilters, changes)

    const requestTile = await screen.findByRole('group', {
      name: 'Total requests',
    })
    expect(await within(requestTile).findByText('3')).toBeVisible()
    expect(
      within(screen.getByRole('group', { name: 'Total Tokens' })).getByText(
        '250'
      )
    ).toBeVisible()
    expect(
      within(screen.getByRole('group', { name: 'Total Cost' })).getByText(
        formatQuotaWithCurrency(2000000, { digitsLarge: 4, digitsSmall: 6 })
      )
    ).toBeVisible()
    expect(screen.getByRole('group', { name: 'Cache Read' })).toHaveTextContent(
      '50'
    )
    expect(screen.getByRole('group', { name: 'Cache Read' })).toHaveTextContent(
      '10'
    )
    expect(getFlowQuotaDates).toHaveBeenCalledWith(
      expect.objectContaining({
        start_timestamp: defaultStartSec,
        end_timestamp: NOW_SEC,
        default_time: 'hour',
      }),
      false
    )
    const modelTable = screen.getByRole('table', { name: 'Model distribution' })
    expect(within(modelTable).getAllByRole('row')[1]).toHaveTextContent(
      'model-b'
    )

    const modelMetric = within(
      screen.getByRole('group', { name: 'Model distribution' })
    )
    await user.click(modelMetric.getByRole('button', { name: 'By cost' }))
    expect(
      modelMetric.getByRole('button', { name: 'By cost' })
    ).toHaveAttribute('aria-pressed', 'true')
    expect(
      within(
        screen.getByRole('table', { name: 'Model distribution' })
      ).getAllByRole('row')[1]
    ).toHaveTextContent('model-a')

    await user.click(screen.getByRole('button', { name: '7 Days' }))
    await waitFor(() => expect(getUserQuotaDates).toHaveBeenCalledTimes(2))
    await waitFor(() => expect(getFlowQuotaDates).toHaveBeenCalledTimes(2))
    const nextFilters = changes[0]
    expect(
      Math.round(
        ((nextFilters.end_timestamp?.getTime() ?? 0) -
          (nextFilters.start_timestamp?.getTime() ?? 0)) /
          86400000
      )
    ).toBe(7)
    expect(nextFilters.time_granularity).toBe('day')
    expect(getUserQuotaDates).toHaveBeenLastCalledWith(
      expect.objectContaining({
        default_time: 'day',
        start_timestamp: Math.floor(
          Math.floor((nextFilters.start_timestamp?.getTime() ?? 0) / 1000)
        ),
      }),
      false
    )
    expect(screen.getByRole('button', { name: '7 Days' })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
    expect(screen.getByRole('button', { name: 'Day' })).toHaveAttribute(
      'aria-pressed',
      'true'
    )
  })

  it('scopes admin charts to the chosen user and exposes channel distribution', async () => {
    useAuthStore
      .getState()
      .auth.setUser({ id: 7, username: 'root', role: ROLE.ADMIN })
    client = renderDashboard({ ...defaultFilters, username: ' alice ' })
    await screen.findByRole('table', { name: 'Channel distribution' })
    expect(getUserQuotaDates).toHaveBeenCalledWith(
      expect.objectContaining({ username: 'alice' }),
      true
    )
    expect(getFlowQuotaDates).toHaveBeenCalledWith(
      expect.objectContaining({ username: 'alice' }),
      true
    )
    expect(
      screen.queryByRole('table', { name: 'API key distribution' })
    ).not.toBeInTheDocument()
    expect(
      screen.getByRole('table', { name: 'Channel distribution' })
    ).toHaveTextContent('primary')
  })

  it('keeps independent panels usable when the trend request fails and retries on demand', async () => {
    vi.mocked(getUserQuotaDates)
      .mockResolvedValueOnce({ success: false, data: [] })
      .mockResolvedValue({ success: true, data: rows })
    const user = userEvent.setup()
    client = renderDashboard(defaultFilters)

    expect(await screen.findByText('Loading failed')).toBeVisible()
    expect(
      await screen.findByRole('table', { name: 'Group distribution' })
    ).toHaveTextContent('standard')
    await user.click(screen.getByRole('button', { name: 'Retry' }))
    const recoveredTable = await screen.findByRole('table', {
      name: 'Model distribution',
    })
    await waitFor(() => expect(recoveredTable).toHaveTextContent('model-b'))
    expect(screen.queryByText('Loading failed')).not.toBeInTheDocument()
  })
})
