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

const streamingLog = {
  ...log,
  ip: '192.0.2.8',
  is_stream: true,
  prompt_tokens: 233771,
  completion_tokens: 1366,
  use_time: 28,
  other: JSON.stringify({
    request_path: '/v1/chat/completions',
    reasoning_effort: 'max',
    billing_unit: 'token',
    cache_tokens: 215600,
    frt: 4550,
  }),
}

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

it('paginates and filters admin consumption logs and opens export without leaving the dashboard', async () => {
  const user = userEvent.setup()
  const get = vi.spyOn(api, 'get').mockImplementation(async (url) => {
    const page = new URL(url, location.origin).searchParams.get('p')
    const items = page === '2' ? [{ ...log, model_name: 'page-two' }] : [log]
    return { data: { success: true, data: { items, total: 11 } } }
  })
  const router = renderPanel(ROLE.ADMIN, 'alice')
  expect(await screen.findByText('sample-model')).toBeVisible()
  expect(screen.getByText('120')).toBeVisible()
  expect(screen.getByText('80')).toBeVisible()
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
  expect(
    screen.queryByRole('link', { name: 'Log search and export' })
  ).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Export' }))
  const dialog = await screen.findByRole('dialog', { name: 'Export logs' })
  expect(dialog).toBeVisible()
  expect(router.state.location.href).toBe('/dashboard/models?tab=usage')
  await user.click(within(dialog).getByRole('button', { name: 'Cancel' }))
  await user.click(screen.getByRole('button', { name: 'Reset' }))
  await waitFor(() => expect(get).toHaveBeenCalledTimes(4))
  expect(get.mock.calls[3][0]).toBe(get.mock.calls[0][0])
})

it('keeps the API key pinned and exposes stream diagnostics and exact token counts from a personal log', async () => {
  const user = userEvent.setup()
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: { items: [streamingLog], total: 1 } },
  })
  renderPanel(ROLE.USER)
  const row = await screen.findByRole('row', { name: /sample-model/ })
  const headers = screen.getAllByRole('columnheader')
  expect(headers.map((header) => header.textContent)).toEqual([
    'API Key',
    'Model',
    'Reasoning Effort',
    'Endpoint',
    'IP',
    'Group',
    'Type',
    'Billing Mode',
    'Tokens',
    'Cost',
    'Details',
    'Latency',
    'Time',
  ])
  expect(headers[0]).toHaveClass('sticky', 'left-0')
  expect(within(row).getAllByRole('cell')[0]).toHaveClass('sticky', 'left-0')
  expect(screen.queryByText('alice')).not.toBeInTheDocument()
  for (const value of [
    'max',
    '/v1/chat/completions',
    '192.0.2.8',
    'premium',
    'Metered',
    '18,171',
    '1,366',
    '215.6K',
    '92.2%',
    '4.55s',
    '28s',
    '48.8 t/s',
  ]) {
    expect(within(row).getByText(value)).toBeVisible()
  }
  const breakdown = within(row).getByRole('button', { name: /Token Breakdown/ })
  breakdown.focus()
  await user.keyboard('{Enter}')
  const details = await screen.findByRole('dialog', { name: 'Token Breakdown' })
  expect(within(details).getByText('215,600')).toBeVisible()
  expect(within(details).getByText('233,771')).toBeVisible()
  await user.keyboard('{Escape}')
  await user.click(within(row).getByRole('button', { name: 'View details' }))
  expect(
    await screen.findByRole('dialog', { name: /Log Details/ })
  ).toBeVisible()
})

it('keeps long names bounded and lets the viewer hide the IP without hiding the endpoint', async () => {
  const user = userEvent.setup()
  const longName = 'enterprise-assistant-production-with-a-long-model-name'
  const longPath = `/v1/models/${longName}:streamGenerateContent`
  const item = {
    ...streamingLog,
    model_name: longName,
    token_name: `team-${longName}`,
    other: JSON.stringify({ request_path: longPath }),
  }
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: { items: [item], total: 1 } },
  })
  renderPanel(ROLE.USER)
  const key = await screen.findByRole('button', {
    name: `API Key: ${item.token_name}`,
  })
  expect(within(key).getByText(item.token_name)).toHaveClass('truncate')
  const model = screen.getByRole('cell', { name: longName })
  expect(within(model).getByText(longName)).toHaveClass('line-clamp-2')
  expect(within(model).getByText(longName).closest('.min-w-36')).not.toBeNull()
  expect(screen.getByText(longPath)).toHaveClass('truncate')
  await user.click(screen.getByRole('button', { name: 'View' }))
  await user.click(await screen.findByRole('menuitemcheckbox', { name: 'IP' }))
  expect(screen.queryByText(streamingLog.ip)).not.toBeInTheDocument()
  expect(screen.getByText(longPath)).toBeVisible()
})

it('sorts the current page by model and time without changing the server filters', async () => {
  const user = userEvent.setup()
  const earlier = {
    ...log,
    id: 2,
    model_name: 'alpha',
    created_at: log.created_at - 60,
  }
  const get = vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: { items: [log, earlier], total: 11 } },
  })
  renderPanel(ROLE.USER)
  await screen.findByText('alpha')
  expect(screen.getByText('Sorting applies to this page only')).toBeVisible()
  expect(screen.getAllByRole('row')[1]).toHaveTextContent('sample-model')
  await user.click(screen.getByRole('button', { name: 'Model' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Asc' }))
  expect(screen.getAllByRole('row')[1]).toHaveTextContent('alpha')
  await user.click(screen.getByRole('button', { name: 'Time' }))
  await user.click(await screen.findByRole('menuitem', { name: 'Desc' }))
  expect(screen.getAllByRole('row')[1]).toHaveTextContent('sample-model')
  expect(get).toHaveBeenCalledTimes(1)
})

it('shows missing measurements as unavailable and never infers a price for an old record', async () => {
  const task = {
    ...log,
    id: 2,
    model_name: 'image-task',
    prompt_tokens: 0,
    completion_tokens: 0,
    other: JSON.stringify({ is_task: true, billing_unit: 'request' }),
  }
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: { items: [{ ...log, use_time: 0 }, task], total: 2 },
    },
  })
  renderPanel(ROLE.USER)
  const row = await screen.findByRole('row', { name: /sample-model/ })
  expect(within(row).queryByText('First token')).not.toBeInTheDocument()
  expect(within(row).queryByText('Metered')).not.toBeInTheDocument()
  expect(row).not.toHaveTextContent(/NaN|Infinity|0 t\/s/)
  const taskRow = screen.getByRole('row', { name: /image-task/ })
  expect(within(taskRow).getByText('Async')).toBeVisible()
  expect(within(taskRow).getByText('Per-request')).toBeVisible()
  expect(
    within(taskRow).queryByRole('button', { name: /Token Breakdown/ })
  ).not.toBeInTheDocument()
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
      data: { success: true, data: { items: [streamingLog], total: 1 } },
    })
  renderPanel(ROLE.USER, 'another-user')
  expect(await screen.findByText('Failed to load logs')).toBeVisible()
  expect(get.mock.calls[0][0]).toMatch(/^\/api\/log\/self\?/)
  expect(get.mock.calls[0][0]).not.toContain('username=')
  expect(
    screen.queryByRole('link', { name: 'View logs' })
  ).not.toBeInTheDocument()
  expect(
    screen.queryByRole('button', { name: 'Export' })
  ).not.toBeInTheDocument()
  await user.click(screen.getByRole('button', { name: 'Refresh' }))
  const token = await screen.findByRole('button', {
    name: 'Token: project-key',
  })
  expect(get).toHaveBeenCalledTimes(2)
  expect(get.mock.calls[1][0]).toBe(get.mock.calls[0][0])
  expect(screen.queryByRole('table')).not.toBeInTheDocument()
  expect(screen.getByText('/v1/chat/completions')).toBeVisible()
  expect(screen.getByText('Metered')).toBeVisible()
  expect(screen.getByText('92.2%')).toBeVisible()
  await user.click(token)
  expect(await screen.findByRole('dialog', { name: 'Token' })).toBeVisible()
})
