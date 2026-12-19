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
import { act, cleanup, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { useAuthStore } from '@/stores/auth-store'

import { usageLogSchema } from '../../data/schema'
import { DashboardUsageLogs } from '../dashboard-usage-logs'

const range = { startTime: 1788840000123, endTime: 1788843600999 }
const log = usageLogSchema.parse({
  id: 1,
  user_id: 8,
  username: 'alice',
  type: 2,
  created_at: 1788840042,
  content: '',
  model_name: 'sample-model',
  token_name: 'project-key',
  group: 'premium',
  quota: 5000,
  prompt_tokens: 120,
  completion_tokens: 80,
  use_time: 2,
})

function renderPanel(role: number, username?: string) {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  useAuthStore.getState().auth.setUser({ id: 7, username: 'viewer', role })
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(STATUS_QUERY_KEY, { log_export_enabled: false })
  const root = createRootRoute()
  const dashboard = createRoute({
    getParentRoute: () => root,
    path: '/dashboard/models',
    component: () => <DashboardUsageLogs {...range} username={username} />,
  })
  const router = createRouter({
    routeTree: root.addChildren([dashboard]),
    history: createMemoryHistory({
      initialEntries: ['/dashboard/models?tab=usage'],
    }),
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return router
}

afterEach(() => {
  cleanup()
  vi.restoreAllMocks()
  useAuthStore.setState(useAuthStore.getInitialState(), true)
  localStorage.clear()
})

it('paginates admin consumption logs locally and passes applied filters to the export page', async () => {
  const user = userEvent.setup()
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    const page = new URL(url, location.origin).searchParams.get('p')
    const items = page === '2' ? [{ ...log, model_name: 'page-two' }] : [log]
    return { data: { success: true, data: { items, total: 11 } } }
  })
  const router = renderPanel(ROLE.ADMIN, 'alice')
  expect(await screen.findByText('sample-model')).toBeVisible()
  expect(screen.getByText('120 / 80')).toBeVisible()
  expect(screen.getByText('$0.01')).toBeVisible()
  expect(screen.getByText('alice')).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Go to next page' }))
  await screen.findByText('page-two')
  await user.type(
    screen.getByRole('textbox', { name: 'Model Name' }),
    'sample-model'
  )
  await user.type(
    screen.getByRole('textbox', { name: 'Token Name' }),
    'project-key'
  )
  await user.type(screen.getByRole('textbox', { name: 'Group' }), ' premium ')
  expect(get).toHaveBeenCalledTimes(2)
  await user.keyboard('{Enter}')
  await screen.findByText('sample-model')
  expect(get).toHaveBeenCalledTimes(3)
  const request = new URL(get.mock.calls[2][0], location.origin)
  expect(request.pathname).toBe('/api/log')
  expect(Object.fromEntries(request.searchParams)).toEqual({
    p: '1',
    page_size: '10',
    type: '2',
    username: 'alice',
    model_name: 'sample-model',
    token_name: 'project-key',
    group: 'premium',
    start_timestamp: '1788840000',
    end_timestamp: '1788843600',
  })
  expect(router.state.location.href).toBe('/dashboard/models?tab=usage')
  const link = screen.getByRole<HTMLAnchorElement>('link', {
    name: 'Log search and export',
  })
  const target = new URL(link.href)
  expect(target.pathname).toBe('/usage-logs/common')
  expect(Object.fromEntries(target.searchParams)).toEqual({
    startTime: '1788840000123',
    endTime: '1788843600999',
    type: '["2"]',
    model: 'sample-model',
    token: 'project-key',
    group: 'premium',
    username: 'alice',
  })
  await user.click(screen.getByRole('button', { name: 'Reset' }))
  await waitFor(() => expect(get).toHaveBeenCalledTimes(4))
  expect(get.mock.calls[3][0]).toBe(get.mock.calls[0][0])
})

it('shows all users by default for admins and clears records and drafts when switching to a regular viewer', async () => {
  const user = userEvent.setup()
  const get = vi
    .spyOn(api, 'get')
    .mockResolvedValueOnce({
      data: { success: true, data: { items: [log], total: 1 } },
    })
    .mockResolvedValue({
      data: { success: true, data: { items: [], total: 0 } },
    })
  renderPanel(ROLE.SUPER_ADMIN)
  await screen.findByText('sample-model')
  expect(get.mock.calls[0][0]).toMatch(/^\/api\/log\?/)
  expect(get.mock.calls[0][0]).not.toContain('username=')
  await user.type(
    screen.getByRole('textbox', { name: 'Token Name' }),
    'private-draft'
  )
  act(() =>
    useAuthStore
      .getState()
      .auth.setUser({ id: 9, role: ROLE.USER, username: 'bob' })
  )
  expect(screen.queryByText('sample-model')).not.toBeInTheDocument()
  expect(screen.getByRole('textbox', { name: 'Token Name' })).toHaveValue('')
  expect(await screen.findByText('No Logs Found')).toBeVisible()
  expect(get.mock.calls[1][0]).toMatch(/^\/api\/log\/self\?/)
  act(() => useAuthStore.getState().auth.reset())
  expect(
    screen.queryByRole('region', { name: 'Usage Logs' })
  ).not.toBeInTheDocument()
  expect(get).toHaveBeenCalledTimes(2)
})

it('keeps previous personal logs hidden while a different account loads the same time range', async () => {
  let finish!: () => void
  const pending = new Promise<void>((resolve) => {
    finish = resolve
  })
  vi.spyOn(api, 'get')
    .mockResolvedValueOnce({
      data: { success: true, data: { items: [log], total: 1 } },
    })
    .mockImplementationOnce(async () => {
      await pending
      return { data: { success: true, data: { items: [], total: 0 } } }
    })
  renderPanel(ROLE.USER)
  await screen.findByText('sample-model')
  act(() =>
    useAuthStore
      .getState()
      .auth.setUser({ id: 10, role: ROLE.USER, username: 'second' })
  )
  expect(screen.queryByText('sample-model')).not.toBeInTheDocument()
  expect(screen.getByRole('button', { name: 'Refresh' })).toBeDisabled()
  expect(screen.getByRole('region', { name: 'Usage Logs' })).toHaveAttribute(
    'aria-busy',
    'true'
  )
  finish()
  expect(await screen.findByText('No Logs Found')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Refresh' })).toBeEnabled()
})

it('ignores a username for personal logs and refreshes a failed query into a mobile detail card', async () => {
  const user = userEvent.setup()
  const original = window.matchMedia
  vi.spyOn(window, 'matchMedia').mockImplementation((query) => ({
    ...original(query),
    matches: query === '(max-width: 640px)',
  }))
  const get = vi
    .spyOn(api, 'get')
    .mockResolvedValueOnce({ data: { success: false } })
    .mockResolvedValue({
      data: { success: true, data: { items: [log], total: 1 } },
    })
  renderPanel(ROLE.USER, 'another-user')
  expect(await screen.findByText('Failed to load logs')).toBeVisible()
  expect(get.mock.calls[0][0]).toMatch(/^\/api\/log\/self\?/)
  expect(get.mock.calls[0][0]).not.toContain('username=')
  expect(
    screen.getByRole('link', { name: 'View logs' }).getAttribute('href')
  ).not.toContain('username')
  await user.click(screen.getByRole('button', { name: 'Refresh' }))
  const token = await screen.findByRole('button', {
    name: 'Token: project-key',
  })
  expect(get).toHaveBeenCalledTimes(2)
  expect(get.mock.calls[1][0]).toBe(get.mock.calls[0][0])
  expect(screen.queryByRole('table')).not.toBeInTheDocument()
  await user.click(token)
  expect(await screen.findByRole('dialog', { name: 'Token' })).toBeVisible()
})
