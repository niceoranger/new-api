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
import { cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { formatQuota } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { ConsoleOverview } from '../console-overview'

vi.mock('@visactor/react-vchart', () => ({ VChart: () => null }))
vi.mock('@visactor/vchart', () => ({
  ThemeManager: { setCurrentTheme: vi.fn() },
}))

// Wednesday 2 December 2026, 14:30 local time.
const NOW = new Date(2026, 11, 2, 14, 30, 0)
const NOW_SEC = Math.floor(NOW.getTime() / 1000)

function at(year: number, month: number, day: number, hour = 0): number {
  return Math.floor(new Date(year, month, day, hour).getTime() / 1000)
}

let client: QueryClient
let usageRequests: Array<{ start: number; end: number }>

beforeEach(() => {
  vi.useFakeTimers({ toFake: ['Date'] })
  vi.setSystemTime(NOW)
  window.localStorage.clear()
  usageRequests = []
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
        return { data: { success: true, data: [] } }
      }
      case '/api/channels/status':
        return { data: { success: true, data: [] } }
      case '/api/notice':
        return { data: 'Welcome to the gateway' }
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

async function renderOverview() {
  const router = createRouter({
    routeTree: createRootRoute({ component: ConsoleOverview }),
    history: createMemoryHistory({ initialEntries: ['/dashboard/overview'] }),
  })
  await router.load()
  return render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
}

describe('console overview', () => {
  it('opens on the last 7 days and greets by the current time of day', async () => {
    await renderOverview()

    expect(
      screen.getByRole('heading', { level: 2, name: 'Good afternoon' })
    ).toBeVisible()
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

  it('shows the empty trend message and wallet shortcuts without usage', async () => {
    await renderOverview()

    expect(await screen.findByText('No usage in this period')).toBeVisible()
    expect(screen.getAllByText(formatQuota(500000)).length).toBeGreaterThan(0)
    for (const name of ['Recharge', 'View all']) {
      const shortcut = screen.getByRole('button', { name })
      expect(shortcut.tagName).toBe('A')
      expect(shortcut).toHaveAttribute('href', '/wallet')
    }
  })
})
