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
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { ThemeProvider } from '@/context/theme-provider'
import type { UserRequestSummary } from '@/features/dashboard/api'
import type { QuotaDataItem } from '@/features/dashboard/types'
import { api } from '@/lib/api'
import { formatQuota } from '@/lib/format'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { useThemeColor } from '@/lib/theme-color'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { ConsoleOverview } from '../console-overview'

vi.mock('@visactor/react-vchart', () => ({ VChart: vi.fn(() => null) }))
vi.mock('@visactor/vchart', () => ({
  ThemeManager: { setCurrentTheme: vi.fn() },
}))
vi.mock('@/lib/theme-color', () => ({ useThemeColor: vi.fn() }))

// Wednesday 2 December 2026, 14:30 local time.
const NOW = new Date(2026, 11, 2, 14, 30, 0)
const NOW_SEC = Math.floor(NOW.getTime() / 1000)

function at(year: number, month: number, day: number, hour = 0): number {
  return Math.floor(new Date(year, month, day, hour).getTime() / 1000)
}

let client: QueryClient
let usageRequests: Array<{ start: number; end: number }>
let usageRows: QuotaDataItem[]
let requestStats: UserRequestSummary
let healthRows: Array<{
  status: number
  response_time: number
  success_rate?: number
  requests?: number
  successes?: number
}>
let failedEndpoints: Set<string>

// Shape of the chart spec this overview renders, reduced to the inked parts.
type TrendSpec = {
  type: string
  line: { style: { stroke: string } }
  area: { style: { fill: { stops: Array<{ color: string }> } } }
  axes: Array<{ label: { style: { fill: string } } }>
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(NOW)
  window.localStorage.clear()
  usageRequests = []
  usageRows = []
  requestStats = {
    prompt_tokens: 0,
    completion_tokens: 0,
    average_use_time: null,
  }
  healthRows = []
  failedEndpoints = new Set()
  vi.mocked(VChart).mockClear()
  // What `useThemeColor` hands back for the clear-blue ink in light mode.
  vi.mocked(useThemeColor).mockReturnValue('rgba(25, 53, 74, 1.00)')
  useSystemConfigStore.setState(useSystemConfigStore.getInitialState(), true)
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'dashboard-user',
    role: 1,
    quota: 500000,
    used_quota: 1200,
    request_count: 42,
  })
  client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    if (failedEndpoints.has(url)) {
      return { data: { success: false, message: 'Unavailable' } }
    }
    switch (url) {
      case '/api/status':
        return {
          data: {
            data: {
              api_info_enabled: false,
              announcements_enabled: false,
              faq_enabled: false,
              uptime_kuma_enabled: false,
            },
          },
        }
      case '/api/pricing':
        return {
          data: {
            success: true,
            data: [],
            vendors: [],
            group_ratio: { default: 1 },
            usable_group: { default: 'Default group' },
          },
        }
      case '/api/token/?p=1&size=1':
        return { data: { success: true, data: { items: [], total: 3 } } }
      case '/api/data/self': {
        const params = (config?.params ?? {}) as Record<string, number>
        usageRequests.push({
          start: params.start_timestamp,
          end: params.end_timestamp,
        })
        return { data: { success: true, data: usageRows } }
      }
      case '/api/data/self/summary':
        return { data: { success: true, data: requestStats } }
      case '/api/channels/status':
        return { data: { success: true, data: healthRows } }
      case '/api/notice':
        return { data: 'Welcome to **the gateway**' }
      default:
        throw new Error(`Unexpected overview request: ${url}`)
    }
  })
})

afterEach(() => {
  cleanup()
  client.clear()
  vi.useRealTimers()
  useAuthStore.setState(useAuthStore.getInitialState(), true)
})

async function renderOverview(theme?: 'light' | 'dark') {
  const router = createRouter({
    routeTree: createRootRoute({ component: ConsoleOverview }),
    history: createMemoryHistory({ initialEntries: ['/dashboard/overview'] }),
  })
  await router.load()
  const content = (
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return render(
    theme ? (
      <ThemeProvider defaultTheme={theme}>{content}</ThemeProvider>
    ) : (
      content
    )
  )
}

describe('console overview', () => {
  it('keeps the six account metrics separate from the selected trend period', async () => {
    usageRows = [
      {
        created_at: at(2026, 11, 1, 23),
        count: 7,
        quota: 500000,
        token_used: 30,
      },
      {
        created_at: at(2026, 11, 2),
        count: 2,
        quota: 1000000,
        token_used: 150,
      },
    ]
    requestStats = {
      prompt_tokens: 120,
      completion_tokens: 30,
      average_use_time: 15,
    }
    healthRows = [
      { status: 1, response_time: 1200, success_rate: 98 },
      { status: 2, response_time: 4000, success_rate: 96 },
    ]
    await renderOverview()
    const tiles = within(
      screen.getByRole('region', { name: 'Usage at a glance' })
    )
    expect(tiles.getAllByRole('group')).toHaveLength(6)
    const requests = tiles.getByRole('group', { name: 'console.todayRequests' })
    expect(await within(requests).findByText('2')).toBeVisible()
    expect(
      tiles.getByRole('group', { name: 'console.todayCost' })
    ).toHaveTextContent(formatQuota(1000000))
    expect(
      tiles.getByRole('group', { name: 'console.todayTokens' })
    ).toHaveTextContent('150')
    const response = tiles.getByRole('group', {
      name: 'console.health.latency',
    })
    expect(await within(response).findByText('15.0s')).toBeVisible()
    expect(response).toHaveTextContent('Average duration of past requests')
    const health = screen.getByRole('region', { name: 'Channel health' })
    expect(health).toHaveTextContent('97%')
    expect(health).toHaveTextContent('1.20s')
    expect(screen.getByRole('list', { name: 'Groups' })).toHaveTextContent(
      'Default group'
    )
    await userEvent
      .setup()
      .click(screen.getByRole('tab', { name: 'Last 30 days' }))
    expect(within(requests).getByText('2')).toBeVisible()
    expect(response).toHaveTextContent('15.0s')
    expect(api.get).toHaveBeenCalledWith(
      '/api/data/self/summary',
      expect.objectContaining({
        params: { start_timestamp: at(2026, 11, 2), end_timestamp: NOW_SEC },
      })
    )
  })

  it('keeps each token count with its label and preserves K/M units across language changes', async () => {
    // The hourly rollup has not caught up to the live request totals yet.
    usageRows = [{ created_at: NOW_SEC, token_used: 483_200 }]
    requestStats = {
      prompt_tokens: 2_986_500,
      completion_tokens: 13_500,
      average_use_time: 0,
    }
    await renderOverview()
    const tokens = within(
      screen.getByRole('group', { name: 'console.todayTokens' })
    )
    expect(await tokens.findByText('3.0M')).toBeVisible()
    expect(tokens.getByText('Input 3.0M')).toHaveClass('whitespace-nowrap')
    expect(tokens.getByText('/')).toHaveClass(
      'hidden',
      '@min-[10rem]/tile:inline'
    )
    expect(tokens.getByText('Output 13.5K')).toHaveClass('whitespace-nowrap')
    expect(
      screen.getByRole('group', { name: 'console.health.latency' })
    ).toHaveTextContent('0.0s')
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
      expect(tokens.getByText('3.0M')).toBeVisible()
      expect(tokens.getByText(/13\.5K/)).toBeVisible()
    }
  })

  it('keeps the usage total but never substitutes channel timing when request details fail', async () => {
    failedEndpoints.add('/api/data/self/summary')
    healthRows = [{ status: 1, response_time: 1200 }]
    usageRows = [{ created_at: NOW_SEC, token_used: 483_200 }]
    await renderOverview()
    const tokens = screen.getByRole('group', { name: 'console.todayTokens' })
    expect(await within(tokens).findByText('483.2K')).toBeVisible()
    expect(tokens).not.toHaveTextContent('Input 0')
    const response = screen.getByRole('group', {
      name: 'console.health.latency',
    })
    expect(await within(response).findByText('—')).toBeVisible()
    expect(
      screen.getByRole('region', { name: 'Channel health' })
    ).toHaveTextContent('1.20s')
  })

  it('shows missing data instead of zero when the usage service rejects a request', async () => {
    failedEndpoints.add('/api/data/self')
    await renderOverview()
    const requests = screen.getByRole('group', {
      name: 'console.todayRequests',
    })
    expect(await within(requests).findByText('—')).toBeVisible()
    expect(screen.getByRole('group', { name: 'API Keys' })).toHaveTextContent(
      '3'
    )
  })

  it('hides disabled key and wallet shortcuts and skips the key query', async () => {
    client.setQueryData(STATUS_QUERY_KEY, {
      SidebarModulesAdmin: JSON.stringify({
        console: { enabled: true, token: false },
        personal: { enabled: true, topup: false },
      }),
    })
    await renderOverview()
    await waitFor(() => expect(usageRequests).toHaveLength(2))
    expect(screen.queryByText('Create API Key')).not.toBeInTheDocument()
    expect(screen.queryByText('Recharge')).not.toBeInTheDocument()
    expect(
      vi
        .mocked(api.get)
        .mock.calls.some(([url]) => url.startsWith('/api/token/'))
    ).toBe(false)
  })

  it('omits View all when orders are hidden instead of linking to the removed logs page', async () => {
    client.setQueryData(STATUS_QUERY_KEY, {
      SidebarModulesAdmin: JSON.stringify({
        personal: { enabled: true, orders: false },
      }),
    })
    await renderOverview()
    expect(await screen.findByText('Recharge')).toBeVisible()
    expect(
      screen.queryByRole('button', { name: 'View all' })
    ).not.toBeInTheDocument()
  })

  it('opens on the last 7 days under the dashboard title', async () => {
    await renderOverview()

    expect(
      screen.getByRole('heading', { level: 2, name: 'Dashboard Overview' })
    ).toBeVisible()
    expect(screen.getByText('console.welcome')).toBeVisible()
    expect(screen.getByRole('tab', { name: 'Last 7 days' })).toHaveAttribute(
      'aria-selected',
      'true'
    )
    await waitFor(() => expect(usageRequests).toHaveLength(2))
    expect(usageRequests).toContainEqual({
      start: at(2026, 10, 25),
      end: NOW_SEC,
    })
    expect(usageRequests).toContainEqual({
      start: at(2026, 11, 1),
      end: NOW_SEC,
    })
  })

  it('requests hourly buckets when switching to the last 24 hours', async () => {
    const user = userEvent.setup()
    await renderOverview()
    await waitFor(() => expect(usageRequests).toHaveLength(2))

    await user.click(screen.getByRole('tab', { name: 'Last 24 hours' }))

    expect(screen.getByRole('tab', { name: 'Last 24 hours' })).toHaveAttribute(
      'aria-selected',
      'true'
    )
    expect(screen.getByRole('tab', { name: 'Last 7 days' })).toHaveAttribute(
      'aria-selected',
      'false'
    )
    await waitFor(() =>
      expect(usageRequests).toContainEqual({
        start: at(2026, 11, 1, 14),
        end: NOW_SEC,
      })
    )
  })

  it('shows the empty trend message, markdown notice, and billing shortcuts without usage', async () => {
    await renderOverview()

    expect(await screen.findByText('No usage in this period')).toBeVisible()
    const tokens = screen.getByRole('group', { name: 'console.todayTokens' })
    expect(tokens).toHaveTextContent('Input 0 / Output 0')
    expect(
      screen.getByRole('group', { name: 'console.health.latency' })
    ).toHaveTextContent('—')
    expect(screen.getAllByText(formatQuota(500000)).length).toBeGreaterThan(0)
    expect(screen.getByText('the gateway').tagName).toBe('STRONG')

    const recharge = screen.getByRole('button', { name: 'Recharge' })
    expect(recharge.tagName).toBe('A')
    expect(recharge).toHaveAttribute('href', '/wallet')

    const viewAll = screen.getByRole('button', { name: 'View all' })
    expect(viewAll.tagName).toBe('A')
    expect(viewAll).toHaveAttribute('href', '/orders')
  })

  it('inks the area trend chart, axis labels and gradient from the theme foreground', async () => {
    await renderOverview()

    await waitFor(() => expect(VChart).toHaveBeenCalled())
    const spec = vi.mocked(VChart).mock.lastCall?.[0].spec as TrendSpec
    expect(useThemeColor).toHaveBeenCalledWith('--foreground')
    expect(spec.type).toBe('area')
    expect(spec.line.style.stroke).toBe('rgba(25, 53, 74, 1)')
    expect(spec.axes[0].label.style.fill).toBe('rgba(25, 53, 74, 0.45)')
    expect(spec.area.style.fill.stops[0].color).toBe('rgba(25, 53, 74, 0.1)')
  })

  it('falls back to light ink in dark mode before CSS variables resolve', async () => {
    vi.mocked(useThemeColor).mockReturnValue(undefined)
    await renderOverview('dark')

    await waitFor(() => expect(VChart).toHaveBeenCalled())
    const spec = vi.mocked(VChart).mock.lastCall?.[0].spec as TrendSpec
    expect(spec.type).toBe('area')
    expect(spec.line.style.stroke).toBe('rgba(236, 235, 231, 1)')
    expect(spec.axes[0].label.style.fill).toBe('rgba(236, 235, 231, 0.45)')
    expect(spec.area.style.fill.stops[0].color).toBe(
      'rgba(236, 235, 231, 0.14)'
    )
  })
})
