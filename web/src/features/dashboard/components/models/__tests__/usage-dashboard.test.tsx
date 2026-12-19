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
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import {
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { VChart } from '@visactor/react-vchart'
import i18n from 'i18next'
import { useState } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { ThemeProvider } from '@/context/theme-provider'
import { Dashboard } from '@/features/dashboard'
import {
  getFlowQuotaDates,
  getModelUsageSummary,
  getUserQuotaDates,
  type ModelUsageSummary,
} from '@/features/dashboard/api'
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
import { api } from '@/lib/api'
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
  getModelUsageSummary: vi.fn(),
  getFlowQuotaDates: vi.fn(),
}))

const NOW = new Date(2026, 11, 18, 12, 0, 0)
const NOW_SEC = Math.floor(NOW.getTime() / 1000)

const summary: ModelUsageSummary = {
  count: 3,
  input_tokens: 160,
  output_tokens: 30,
  cache_tokens: 60,
  cache_read_tokens: 50,
  cache_write_tokens: 10,
  quota: 2_000_000,
  standard_quota: 4_000_000,
  average_use_time: 14.66,
}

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
  vi.mocked(getModelUsageSummary).mockReset().mockResolvedValue({
    success: true,
    data: summary,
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
  it.each([ROLE.USER, ROLE.ADMIN])(
    'omits Flow for role %i and keeps the analytics switcher only for admins',
    async (role) => {
      useAuthStore.getState().auth.setUser({ id: 42, username: 'alice', role })
      vi.spyOn(api, 'get').mockResolvedValue({
        data: { success: true, data: { models: [] } },
      })
      const root = createRootRoute()
      const auth = createRoute({
        getParentRoute: () => root,
        id: '_authenticated',
      })
      const dashboard = createRoute({
        getParentRoute: () => auth,
        path: 'dashboard/$section',
        component: Dashboard,
      })
      const router = createRouter({
        routeTree: root.addChildren([auth.addChildren([dashboard])]),
        history: createMemoryHistory({ initialEntries: ['/dashboard/models'] }),
      })
      client = new QueryClient({
        defaultOptions: { queries: { retry: false } },
      })
      render(
        <QueryClientProvider client={client}>
          <ThemeProvider defaultTheme='light'>
            <RouterProvider router={router} />
          </ThemeProvider>
        </QueryClientProvider>
      )

      expect(
        await screen.findByRole('button', { name: 'Preferences' })
      ).toBeVisible()
      expect(screen.getByRole('button', { name: 'Filter' })).toBeVisible()
      expect(
        screen.queryByRole('tab', { name: 'Flow' })
      ).not.toBeInTheDocument()
      if (role === ROLE.ADMIN) {
        expect(
          screen.getByRole('tab', { name: 'Model Call Analytics' })
        ).toHaveAttribute('aria-selected', 'true')
        expect(
          screen.getByRole('tab', { name: 'User Analytics' })
        ).toBeVisible()
      } else {
        expect(screen.queryByRole('tablist')).not.toBeInTheDocument()
      }
    }
  )

  it('renders period totals and switches range, granularity and ranking together', async () => {
    const user = userEvent.setup()
    const changes: DashboardFilters[] = []
    client = renderDashboard(defaultFilters, changes)

    const requestTile = await screen.findByRole('group', {
      name: 'Total requests',
    })
    expect(await within(requestTile).findByText('3')).toBeVisible()
    expect(requestTile).toHaveTextContent('Average RPM')
    const tokens = within(screen.getByRole('group', { name: 'Total tokens' }))
    expect(tokens.getByText('250')).toBeVisible()
    expect(tokens.getByText('Input: 160')).toBeVisible()
    expect(tokens.getByText('Output: 30')).toBeVisible()
    expect(tokens.getByText('Cache: 60')).toBeVisible()
    const spend = within(screen.getByRole('group', { name: 'Total spent' }))
    expect(
      spend.getByText(
        formatQuotaWithCurrency(2000000, { digitsLarge: 4, digitsSmall: 6 })
      )
    ).toBeVisible()
    expect(spend.getByText('Standard')).toBeVisible()
    expect(spend.getByText('$8', { selector: 's' })).toBeVisible()
    expect(
      screen.getByRole('group', { name: 'Average duration' })
    ).toHaveTextContent('14.66s')
    expect(screen.queryByRole('group', { name: 'Cache Read' })).toBeNull()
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
    expect(getModelUsageSummary).toHaveBeenLastCalledWith(
      {
        start_timestamp: NOW_SEC - 7 * 86400,
        end_timestamp: NOW_SEC,
        username: undefined,
      },
      false,
      expect.any(AbortSignal)
    )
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

  it('keeps the live total and each compact token count together across language changes', async () => {
    vi.mocked(getModelUsageSummary).mockResolvedValue({
      success: true,
      data: {
        ...summary,
        input_tokens: 12_063_120,
        output_tokens: 741_430,
        cache_tokens: 169_684_000,
        cache_read_tokens: 169_684_000,
        cache_write_tokens: 0,
        average_use_time: 0,
      },
    })
    client = renderDashboard(defaultFilters)
    const tokens = within(screen.getByRole('group', { name: 'Total tokens' }))
    expect(await tokens.findByText('182.49M')).toHaveAttribute(
      'title',
      '182,488,550'
    )
    expect(tokens.getByText('Input: 12.06M')).toHaveClass('whitespace-nowrap')
    expect(tokens.getByText('Output: 741.43K')).toHaveClass('whitespace-nowrap')
    for (const separator of tokens.getAllByText('/')) {
      expect(separator).toHaveClass('hidden', '@min-[14rem]/tile:inline')
    }
    expect(
      screen.getByRole('group', { name: 'Average duration' })
    ).toHaveTextContent('0.00s')
    try {
      for (const language of [
        'zhCN',
        'zhTW',
        'fr',
        'ja',
        'ru',
        'vi',
        'invalid_locale',
        'en',
      ]) {
        await act(() => i18n.changeLanguage(language))
        expect(tokens.getByText('182.49M')).toBeVisible()
        expect(tokens.getByText(/169\.68M/)).toBeVisible()
        expect(tokens.getByText(/741\.43K/)).toBeVisible()
      }
    } finally {
      await act(() => i18n.changeLanguage('en'))
    }
  })

  it('opens token details by keyboard and shows the cache total and reads without a write row', async () => {
    vi.mocked(getModelUsageSummary).mockResolvedValue({
      success: true,
      data: { ...summary, cache_tokens: 55 },
    })
    const user = userEvent.setup()
    client = renderDashboard(defaultFilters)
    const trigger = await screen.findByRole('button', {
      name: 'Cache: 55 · Token Breakdown',
    })
    expect(trigger).toHaveTextContent('Cache: 55')
    expect(trigger).toHaveAttribute('aria-expanded', 'false')
    await user.tab()
    expect(trigger).toHaveFocus()
    await user.keyboard('{Enter}')
    const dialog = within(
      await screen.findByRole('dialog', { name: 'Token Breakdown' })
    )
    expect(trigger).toHaveAttribute('aria-expanded', 'true')
    expect(dialog.getByText('Cache Read').nextElementSibling).toHaveTextContent(
      '50'
    )
    expect(dialog.getByText('Cache').nextElementSibling).toHaveTextContent('55')
    expect(dialog.queryByText('Cache Write')).not.toBeInTheDocument()
    expect(dialog.getByText(/Overlapping cache/)).toBeVisible()
    await user.keyboard('{Escape}')
    await waitFor(() =>
      expect(trigger).toHaveAttribute('aria-expanded', 'false')
    )
  })

  it('falls back to hourly totals without inventing duration or standard price when the summary fails', async () => {
    vi.mocked(getModelUsageSummary).mockRejectedValue(new Error('offline'))
    client = renderDashboard(defaultFilters)
    const tokens = within(screen.getByRole('group', { name: 'Total tokens' }))
    expect(await tokens.findByText('250')).toBeVisible()
    expect(tokens.queryByText(/Input:/)).toBeNull()
    const spend = screen.getByRole('group', { name: 'Total spent' })
    expect(spend).toHaveTextContent('$4')
    expect(spend).toHaveTextContent('Standard —')
    expect(spend).not.toHaveTextContent('Per request')
    expect(
      screen.getByRole('group', { name: 'Average duration' })
    ).toHaveTextContent('—')
  })

  it.each([
    [2_000_000, '$4'],
    [2_000_001, '$4'],
    [1_000_000, '$2'],
    [0, '$0'],
  ] as const)(
    'shows standard quota %i without implying a discount when the displayed amount is not higher',
    async (standardQuota, amount) => {
      vi.mocked(getModelUsageSummary).mockResolvedValue({
        success: true,
        data: { ...summary, standard_quota: standardQuota },
      })
      client = renderDashboard(defaultFilters)
      const spend = screen.getByRole('group', { name: 'Total spent' })
      expect(await within(spend).findByTitle('$4')).toBeVisible()
      expect(spend).toHaveTextContent(`Standard ${amount}`)
      expect(within(spend).queryByText(amount, { selector: 's' })).toBeNull()
      expect(spend).not.toHaveTextContent('Per request')
    }
  )

  it('marks an incomplete standard total as unavailable without hiding the measured duration', async () => {
    vi.mocked(getModelUsageSummary).mockResolvedValue({
      success: true,
      data: { ...summary, standard_quota: null, average_use_time: 15.789 },
    })
    client = renderDashboard(defaultFilters)
    const spend = screen.getByRole('group', { name: 'Total spent' })
    expect(await within(spend).findByText('$4')).toBeVisible()
    expect(spend).toHaveTextContent('Standard —')
    expect(spend).not.toHaveTextContent('Per request')
    expect(
      screen.getByRole('group', { name: 'Average duration' })
    ).toHaveTextContent('15.79s')
  })

  it('keeps zero usage distinct from an unavailable average and does not imply a discount', async () => {
    vi.mocked(getModelUsageSummary).mockResolvedValue({
      success: true,
      data: {
        count: 0,
        input_tokens: 0,
        output_tokens: 0,
        cache_tokens: 0,
        cache_read_tokens: 0,
        cache_write_tokens: 0,
        quota: 0,
        standard_quota: null,
        average_use_time: null,
      },
    })
    vi.mocked(getUserQuotaDates).mockResolvedValue({ success: true, data: [] })
    client = renderDashboard(defaultFilters)
    const tokens = within(screen.getByRole('group', { name: 'Total tokens' }))
    expect(await tokens.findByText('0')).toBeVisible()
    expect(tokens.getByText('Cache: 0')).toBeVisible()
    expect(
      screen.getByRole('group', { name: 'Total spent' })
    ).not.toHaveTextContent(/Standard|Per request/)
    expect(
      screen.getByRole('group', { name: 'Average duration' })
    ).toHaveTextContent('—')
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
    expect(getModelUsageSummary).toHaveBeenCalledWith(
      expect.objectContaining({ username: 'alice' }),
      true,
      expect.any(AbortSignal)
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
