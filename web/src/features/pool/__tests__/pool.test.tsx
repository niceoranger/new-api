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
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import type { TaskPluginOption } from '@/features/channels/api'
import type { PluginCredentialSummary } from '@/features/channels/lib/plugin-login'
import {
  channelSchema,
  type Channel,
  type KeyStatus,
} from '@/features/channels/types'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { Route as PoolRoute } from '@/routes/_authenticated/pool'
import { useAuthStore } from '@/stores/auth-store'

import { PoolPage } from '..'

vi.mock('@/lib/lobe-icon', () => ({ getLobeIcon: () => null }))

const codexOption: TaskPluginOption = {
  key: 'codex',
  name: 'Codex',
  icon: 'OpenAI',
  models: [],
  provider: true,
  login: true,
  import: true,
  account_login: true,
}
const claudeOption: TaskPluginOption = {
  key: 'claude',
  name: 'Claude',
  icon: 'Claude.Color',
  models: [],
  provider: true,
  login: true,
}
const copilotOption: TaskPluginOption = {
  key: 'copilot',
  name: 'GitHub Copilot',
  icon: 'GithubCopilot',
  models: [],
  provider: true,
  login: true,
}

let channels: Channel[]
let credentials: Record<number, PluginCredentialSummary[]>
let keyStatuses: Record<number, KeyStatus[]>
let importResult: {
  total: number
  created: number
  failed: number
  items: Array<{
    index: number
    label?: string
    account_id?: string
    error?: string
  }>
}
let client: QueryClient

function findAccountRow(text: string): HTMLElement {
  const row = screen
    .getAllByRole('row')
    .find((item) => item.textContent?.includes(text))
  if (!row) throw new Error(`No account row for ${text}`)
  return row
}

function poolChannel(overrides: Record<string, unknown>) {
  return channelSchema.parse({
    id: 7,
    type: 61,
    key: '',
    name: 'Codex Pool',
    status: 1,
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 1767000000,
    group: 'default',
    models: 'gpt-5-codex',
    setting: JSON.stringify({ task_plugin_key: 'codex' }),
    ...overrides,
  })
}

const multiKeyInfo = {
  is_multi_key: true,
  multi_key_size: 2,
  multi_key_polling_index: 0,
  multi_key_mode: 'random',
}

beforeEach(() => {
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'root',
    role: ROLE.SUPER_ADMIN,
  })
  channels = [
    poolChannel({
      id: 7,
      name: 'Main Pool',
      channel_info: multiKeyInfo,
      balance_updated_time: 1767000000,
      balance_detail: {
        keys: {
          '0': {
            windows: [
              {
                name: { en: '5-hour window', zh: '5 小时窗口' },
                used: 35.5,
                limit: 100,
                unit: '%',
                resetAt: 1900000000,
              },
            ],
          },
          '1': {
            windows: [{ name: { en: 'Weekly window' }, used: 100, limit: 100 }],
          },
        },
      },
    }),
    poolChannel({
      id: 8,
      name: 'Other Pool',
      channel_info: multiKeyInfo,
      setting: JSON.stringify({ task_plugin_key: 'not-codex' }),
    }),
  ]
  credentials = {
    7: [
      { index: 0, label: 'dev-a@example.com', account_id: 'acct-a' },
      {
        index: 1,
        label: 'dev-b@example.com',
        account_id: 'acct-b',
        needs_login: true,
      },
    ],
  }
  keyStatuses = {
    7: [
      { index: 0, status: 1 },
      {
        index: 1,
        status: 3,
        reason: 'ChatGPT account quota is used up',
      },
    ],
  }
  importResult = {
    total: 3,
    created: 2,
    failed: 1,
    items: [
      { index: 1, label: 'first@example.com', account_id: 'acct-first' },
      { index: 2, error: 'invalid credential' },
      { index: 3, label: 'second@example.com', account_id: 'acct-second' },
    ],
  }
  client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/channel/') {
      return {
        data: {
          success: true,
          data: {
            items: channels,
            total: channels.length,
            page: 1,
            page_size: 100,
          },
        },
      }
    }
    if (url === '/api/channel/7') {
      return {
        data: { success: true, data: channels.find((item) => item.id === 7) },
      }
    }
    if (url === '/api/task_plugin_options') {
      return {
        data: {
          success: true,
          data: [codexOption, claudeOption, copilotOption],
        },
      }
    }
    const credentialsMatch = /^\/api\/channel\/(\d+)\/plugin_credentials$/.exec(
      url
    )
    if (credentialsMatch) {
      return {
        data: {
          success: true,
          data: { items: credentials[Number(credentialsMatch[1])] ?? [] },
        },
      }
    }
    if (/^\/api\/channel\/update_balance\/\d+$/.test(url)) {
      return { data: { success: true } }
    }
    throw new Error(`Unexpected GET ${url}`)
  })
  vi.spyOn(api, 'post').mockImplementation(async (url, body) => {
    if (url === '/api/channel/multi_key/manage') {
      const params = body as { action: string; channel_id: number }
      if (params.action === 'get_key_status') {
        const keys = keyStatuses[params.channel_id] ?? []
        return {
          data: {
            success: true,
            data: {
              keys,
              total: keys.length,
              page: 1,
              page_size: 500,
              total_pages: 1,
              enabled_count: keys.filter((key) => key.status === 1).length,
              manual_disabled_count: 0,
              auto_disabled_count: keys.filter((key) => key.status === 3)
                .length,
            },
          },
        }
      }
      return { data: { success: true } }
    }
    if (url === '/api/channel') {
      return { data: { success: true, data: { ids: [9] } } }
    }
    if (url === '/api/channel/7/plugin_import') {
      return { data: { success: true, data: importResult } }
    }
    if (/^\/api\/channel\/\d+\/plugin_login$/.test(url)) {
      // A server sign-in comes back as its account form.
      const server = (body as { server?: boolean }).server === true
      return {
        data: {
          success: true,
          data: {
            flow: server ? 'server-flow' : 'flow-1',
            step: server
              ? {
                  type: 'fields',
                  fields: [
                    {
                      name: 'password',
                      label: 'Password',
                      type: 'password',
                      required: true,
                    },
                  ],
                }
              : {
                  type: 'device',
                  user_code: 'ABCD-EFGH',
                  verification_uri: 'https://auth.openai.com/codex/device',
                  interval: 30,
                  expires_at: Math.floor(Date.now() / 1000) + 600,
                },
          },
        },
      }
    }
    throw new Error(`Unexpected POST ${url}`)
  })
})

afterEach(() => {
  cleanup()
  client.clear()
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset()
})

async function renderPool(channelId?: number) {
  const history = createMemoryHistory({
    initialEntries: [channelId ? `/pool?channelId=${channelId}` : '/pool'],
  })
  const root = createRootRoute()
  const authenticated = createRoute({
    getParentRoute: () => root,
    id: '_authenticated',
  })
  const pool = createRoute({
    getParentRoute: () => authenticated,
    path: '/pool/',
    validateSearch: PoolRoute.options.validateSearch,
    component: PoolPage,
  })
  const router = createRouter({
    routeTree: root.addChildren([authenticated.addChildren([pool])]),
    history,
  })
  await router.load()
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return history
}

test('shows pool channels with each account status and quota window', async () => {
  await renderPool()

  await screen.findByText('dev-a@example.com')

  expect(screen.getByRole('heading', { name: 'Account pool' })).toBeVisible()
  expect(screen.queryByText(/Other Pool/)).toBeNull()

  const rowA = findAccountRow('dev-a@example.com')
  const rowB = findAccountRow('dev-b@example.com')
  expect(within(rowA).getByText('Enabled')).toBeVisible()
  expect(within(rowA).getByText('5-hour window')).toBeVisible()
  expect(within(rowA).getByText('Quota 65%')).toBeVisible()
  expect(within(rowA).getByText(/Resets at/)).toBeVisible()
  expect(within(rowB).getByText('Needs login')).toBeVisible()
  expect(
    within(rowB).getByText('ChatGPT account quota is used up')
  ).toBeVisible()
  expect(within(rowB).getByText('Quota 0%')).toBeVisible()
  // A provider that reported no subscription end adds no line.
  expect(within(rowA).queryByText(/Subscription ends/)).toBeNull()
})

test('opening a linked pool fetches only the selected channel and links back to all pools', async () => {
  channels.push(poolChannel({ id: 11, name: 'Another pool' }))
  await renderPool(7)
  expect(await screen.findByText('dev-a@example.com')).toBeVisible()
  expect(screen.queryByRole('heading', { name: 'Another pool' })).toBeNull()
  expect(api.get).not.toHaveBeenCalledWith('/api/channel/', expect.anything())
  expect(screen.getByRole('link', { name: 'View all pools' })).toHaveAttribute(
    'href',
    '/pool'
  )
})

test('deleting a linked pool returns to all pools without refetching the deleted channel', async () => {
  channels.push(poolChannel({ id: 11, name: 'Another pool' }))
  const user = userEvent.setup()
  vi.spyOn(api, 'delete').mockImplementation(async () => {
    channels = channels.filter((channel) => channel.id !== 7)
    return { data: { success: true } }
  })
  const history = await renderPool(7)
  await screen.findByText('dev-a@example.com')
  vi.mocked(api.get).mockClear()
  await user.click(screen.getByRole('button', { name: 'Delete pool' }))
  await user.click(await screen.findByRole('button', { name: 'Continue' }))
  expect(
    await screen.findByRole('heading', { name: 'Another pool' })
  ).toBeVisible()
  expect(history.location.href).toBe('/pool')
  expect(api.get).not.toHaveBeenCalledWith('/api/channel/7')
})

test('a direct link to a non-pool channel does not expose its credentials', async () => {
  channels = [poolChannel({ type: 57 })]
  await renderPool(7)
  expect(await screen.findByText('Pool not found')).toBeVisible()
  expect(api.get).not.toHaveBeenCalledWith(
    '/api/channel/7/plugin_credentials',
    expect.anything()
  )
  expect(screen.queryByRole('button', { name: 'Add account' })).toBeNull()
})

test.each([
  ['random', 'polling'],
  ['polling', 'random'],
] as const)(
  'changing a pool strategy from %s to %s updates just that channel and mode',
  async (initial, next) => {
    channels = [
      poolChannel({
        channel_info: { ...multiKeyInfo, multi_key_mode: initial },
      }),
    ]
    const put = vi.spyOn(api, 'put').mockImplementation(async () => {
      channels = [
        poolChannel({
          channel_info: { ...multiKeyInfo, multi_key_mode: next },
        }),
      ]
      return { data: { success: true } }
    })
    const user = userEvent.setup()
    await renderPool()
    const strategy = await screen.findByRole('combobox', {
      name: 'Multi-Key Strategy',
    })
    expect(strategy).toHaveValue(initial)
    await user.selectOptions(strategy, next)
    await waitFor(() => expect(strategy).toHaveValue(next))
    expect(put).toHaveBeenCalledWith(
      '/api/channel/',
      { id: 7, multi_key_mode: next },
      expect.anything()
    )
    if (next === 'polling') {
      expect(screen.getByText(/Polling mode requires Redis/)).toBeVisible()
    }
  }
)

test('a rejected strategy update leaves the saved mode selected', async () => {
  const put = vi
    .spyOn(api, 'put')
    .mockResolvedValue({ data: { success: false, message: 'Update rejected' } })
  const user = userEvent.setup()
  await renderPool()
  const strategy = await screen.findByRole('combobox', {
    name: 'Multi-Key Strategy',
  })
  await user.selectOptions(strategy, 'polling')
  await waitFor(() => expect(put).toHaveBeenCalledOnce())
  await waitFor(() => expect(strategy).toBeEnabled())
  expect(strategy).toHaveValue('random')
})

test('an operator without sensitive write cannot change the strategy or add accounts', async () => {
  useAuthStore.getState().auth.setUser({
    id: 10,
    username: 'operator',
    role: ROLE.ADMIN,
    permissions: {
      admin_permissions: {
        channel: { read: true, operate: true, write: true },
      },
    },
  })
  await renderPool()
  await screen.findByText('dev-a@example.com')
  expect(
    screen.getByRole('combobox', { name: 'Multi-Key Strategy' })
  ).toBeDisabled()
  expect(screen.getByRole('button', { name: 'Add account' })).toBeDisabled()
  expect(
    screen.getAllByRole('button', { name: 'Log in again' })[0]
  ).toBeDisabled()
})

test('multi-key pools keep the bulk key manager and credential expiry alongside account status', async () => {
  credentials[7] = [
    { index: 0, label: 'dev-a@example.com', expires_at: 1_900_000_000 },
    { index: 1, label: 'dev-b@example.com' },
  ]
  const user = userEvent.setup()
  await renderPool()
  await screen.findByText('dev-a@example.com')
  expect(
    within(findAccountRow('dev-a@example.com')).getByText(
      /^Credential expires /
    )
  ).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Manage Keys' }))
  const manager = await screen.findByRole('dialog', {
    name: /Multi-Key Management/,
  })
  expect(
    await within(manager).findByRole('button', { name: 'Disable All' })
  ).toBeVisible()
  expect(within(manager).getByText('Main Pool')).toBeVisible()
})

test('switching a single account replaces it rather than appending to the pool', async () => {
  channels = [poolChannel({})]
  credentials = { 7: [{ index: 0, label: 'single@example.com' }] }
  const user = userEvent.setup()
  await renderPool()
  await screen.findByText('single@example.com')
  expect(
    screen.queryByRole('combobox', { name: 'Multi-Key Strategy' })
  ).toBeNull()
  await user.click(screen.getByRole('button', { name: 'Switch account' }))
  await screen.findByRole('dialog', { name: 'Log in to Codex' })
  expect(api.post).toHaveBeenCalledWith(
    '/api/channel/7/plugin_login',
    { key_index: null, server: true },
    expect.anything()
  )
})

test('adding a second account keeps the first and unlocks the pool strategy after login', async () => {
  channels = [poolChannel({})]
  credentials = { 7: [{ index: 0, label: 'first@example.com' }] }
  const originalPost = vi.mocked(api.post).getMockImplementation()
  vi.mocked(api.post).mockImplementation(async (url, body, config) => {
    if (url !== '/api/channel/7/plugin_login') {
      return originalPost?.(url, body, config)
    }
    const second = { index: 1, label: 'second@example.com' }
    channels = [poolChannel({ channel_info: multiKeyInfo })]
    credentials[7] = [...(credentials[7] ?? []), second]
    keyStatuses[7] = [
      { index: 0, status: 1 },
      { index: 1, status: 1 },
    ]
    return {
      data: {
        success: true,
        data: { flow: 'flow-1', step: { type: 'done', credential: second } },
      },
    }
  })
  const user = userEvent.setup()
  await renderPool(7)
  await screen.findByText('first@example.com')
  expect(
    screen.queryByRole('combobox', { name: 'Multi-Key Strategy' })
  ).toBeNull()
  await user.click(screen.getByRole('button', { name: 'Add account' }))
  await user.click(await screen.findByRole('button', { name: 'Done' }))
  expect(api.post).toHaveBeenCalledWith(
    '/api/channel/7/plugin_login',
    { add: true, server: true },
    expect.anything()
  )
  expect(
    await screen.findByRole('combobox', { name: 'Multi-Key Strategy' })
  ).toHaveValue('random')
  expect(screen.getByText('first@example.com')).toBeVisible()
  expect(screen.getByText('second@example.com')).toBeVisible()
  expect(screen.queryByRole('button', { name: 'Switch account' })).toBeNull()
})

test('adding the first account to an empty pool starts a new login', async () => {
  channels = [poolChannel({ status: 3 })]
  credentials = { 7: [] }
  const user = userEvent.setup()
  await renderPool()
  await screen.findByText(/No accounts yet/)
  expect(screen.queryByRole('button', { name: 'Switch account' })).toBeNull()
  await user.click(screen.getByRole('button', { name: 'Add account' }))
  await screen.findByRole('dialog', { name: 'Log in to Codex' })
  expect(api.post).toHaveBeenCalledWith(
    '/api/channel/7/plugin_login',
    { key_index: null, server: true },
    expect.anything()
  )
})

test('shows the subscription end and the days left under an account status', async () => {
  const now = Math.floor(Date.now() / 1000)
  // A little under 27 days left rounds up to 27.
  const endsAt = now + 27 * 86_400 - 3_600
  channels = [
    poolChannel({ id: 7, name: 'Main Pool', channel_info: multiKeyInfo }),
  ]
  credentials = {
    7: [
      {
        index: 0,
        label: 'dev-a@example.com',
        subscription_expires_at: endsAt,
      },
      {
        index: 1,
        label: 'dev-b@example.com',
        subscription_expires_at: now - 86_400,
      },
    ],
  }
  keyStatuses = {
    7: [
      { index: 0, status: 1 },
      { index: 1, status: 1 },
    ],
  }
  await renderPool()
  await screen.findByText('dev-a@example.com')

  const rowA = findAccountRow('dev-a@example.com')
  const lineA = within(rowA).getByText(
    /^Subscription ends .* · 27 days remaining$/
  )
  expect(lineA).toBeVisible()
  expect(lineA).toHaveTextContent(String(new Date(endsAt * 1000).getFullYear()))

  const rowB = findAccountRow('dev-b@example.com')
  expect(
    within(rowB).getByText(/^Subscription ends .* · Expired$/)
  ).toBeVisible()
  expect(within(rowB).queryByText(/days remaining/)).toBeNull()
})

test('shows the quota failure reason under the last reading and under Not synced', async () => {
  channels = [
    poolChannel({
      id: 7,
      name: 'Main Pool',
      channel_info: multiKeyInfo,
      balance_detail: {
        keys: {
          '0': {
            windows: [{ name: { en: 'Weekly window' }, used: 20, limit: 100 }],
            error: 'ChatGPT usage request failed with status 403',
          },
          '1': { windows: [], error: 'plugin credential needs a new login' },
        },
      },
    }),
  ]
  credentials = {
    7: [
      { index: 0, label: 'dev-a@example.com' },
      { index: 1, label: 'dev-b@example.com' },
    ],
  }
  keyStatuses = {
    7: [
      { index: 0, status: 1 },
      { index: 1, status: 1 },
    ],
  }
  await renderPool()
  await screen.findByText('dev-a@example.com')

  const rowA = findAccountRow('dev-a@example.com')
  expect(within(rowA).getByText('Quota 80%')).toBeVisible()
  expect(
    within(rowA).getByText('ChatGPT usage request failed with status 403')
  ).toBeVisible()

  const rowB = findAccountRow('dev-b@example.com')
  expect(within(rowB).getByText('Not synced')).toBeVisible()
  expect(
    within(rowB).getByText('plugin credential needs a new login')
  ).toBeVisible()
})

test('pool cards scroll in the page content area instead of being clipped', async () => {
  await renderPool()
  await screen.findByText('dev-a@example.com')

  // The first ancestor of a pool card that manages overflow has to be the
  // scrolling page content; a clipping one cuts off every card past it.
  let overflowAncestor: HTMLElement | null = screen.getByRole('heading', {
    name: 'Main Pool',
  })
  while (
    overflowAncestor &&
    ![...overflowAncestor.classList].some((name) =>
      name.startsWith('overflow-')
    )
  ) {
    overflowAncestor = overflowAncestor.parentElement
  }

  expect(overflowAncestor).toHaveClass('overflow-auto')
  expect(overflowAncestor).not.toHaveClass('overflow-hidden')
})

test('refreshing quota and disabling an account call the channel APIs', async () => {
  const user = userEvent.setup()
  await renderPool()
  await screen.findByText('dev-a@example.com')

  await user.click(screen.getByRole('button', { name: 'Refresh quota' }))
  await waitFor(() =>
    expect(api.get).toHaveBeenCalledWith(
      '/api/channel/update_balance/7',
      expect.anything()
    )
  )

  const rowA = findAccountRow('dev-a@example.com')
  await user.click(within(rowA).getByRole('button', { name: 'Disable' }))

  await waitFor(() =>
    expect(api.post).toHaveBeenCalledWith(
      '/api/channel/multi_key/manage',
      { channel_id: 7, action: 'disable_key', key_index: 0 },
      expect.anything()
    )
  )
})

test('adding a Codex account signs in on the server and asks for the password', async () => {
  const user = userEvent.setup()
  await renderPool()
  await screen.findByText('dev-a@example.com')

  await user.click(screen.getByRole('button', { name: 'Add account' }))

  const dialog = await screen.findByRole('dialog', { name: 'Log in to Codex' })
  expect(await within(dialog).findByLabelText('Password *')).toBeVisible()
  expect(
    within(dialog).getByText(
      'The account is signed in from this server, which keeps its password and 2FA secret to sign in again.'
    )
  ).toBeVisible()
  expect(
    within(dialog).getByRole('button', {
      name: 'Sign in in a browser instead',
    })
  ).toBeVisible()
  expect(api.post).toHaveBeenCalledWith(
    '/api/channel/7/plugin_login',
    { add: true, server: true },
    expect.anything()
  )
})

test('logging in again signs in on the server for a plugin the gateway signs in to', async () => {
  const user = userEvent.setup()
  await renderPool()
  await screen.findByText('dev-a@example.com')

  await user.click(
    within(findAccountRow('dev-a@example.com')).getByRole('button', {
      name: 'Log in again',
    })
  )

  const dialog = await screen.findByRole('dialog', {
    name: 'Log in again to Codex',
  })
  expect(await within(dialog).findByLabelText('Password *')).toBeVisible()
  expect(api.post).toHaveBeenCalledWith(
    '/api/channel/7/plugin_login',
    { key_index: 0, server: true },
    expect.anything()
  )
})

test('logging in again on another provider keeps the login in a browser', async () => {
  channels = [
    poolChannel({
      id: 9,
      name: 'Claude Pool',
      models: 'claude-sonnet-4-5',
      setting: JSON.stringify({ task_plugin_key: 'claude' }),
    }),
  ]
  credentials = {
    9: [{ index: 0, label: 'max@example.com', account_id: 'acct-max' }],
  }
  keyStatuses = { 9: [{ index: 0, status: 1 }] }
  const user = userEvent.setup()
  await renderPool()
  await screen.findByText('max@example.com')

  await user.click(screen.getByRole('button', { name: 'Log in again' }))

  const dialog = await screen.findByRole('dialog', {
    name: 'Log in again to Claude',
  })
  expect(await within(dialog).findByText('ABCD-EFGH')).toBeVisible()
  expect(api.post).toHaveBeenCalledWith(
    '/api/channel/9/plugin_login',
    { key_index: 0 },
    expect.anything()
  )
  expect(
    within(dialog).queryByRole('button', {
      name: 'Sign in in a browser instead',
    })
  ).not.toBeInTheDocument()
})

test('an empty pool offers creating a channel and validates its form', async () => {
  channels = []
  const user = userEvent.setup()
  await renderPool()

  expect(await screen.findByText('No pool yet')).toBeVisible()
  await user.click(screen.getAllByRole('button', { name: 'Create pool' })[0])

  const dialog = await screen.findByRole('dialog', {
    name: 'Create pool',
  })
  await user.click(within(dialog).getByRole('button', { name: 'Create' }))

  expect(await within(dialog).findByText('Name is required')).toBeVisible()
  expect(within(dialog).getByText('Models are required')).toBeVisible()

  await user.type(within(dialog).getByLabelText('Pool name'), 'Team Pool')
  await user.type(
    within(dialog).getByLabelText('Models'),
    'gpt-5-codex,gpt-5.1-codex'
  )
  await user.click(within(dialog).getByRole('button', { name: 'Create' }))

  await waitFor(() =>
    expect(api.post).toHaveBeenCalledWith(
      '/api/channel',
      {
        mode: 'single',
        channel: {
          type: 61,
          name: 'Team Pool',
          key: '',
          group: 'default',
          models: 'gpt-5-codex,gpt-5.1-codex',
          setting: JSON.stringify({ task_plugin_key: 'codex' }),
        },
      },
      expect.anything()
    )
  )
})

test('shows a pool channel for every login provider plugin', async () => {
  channels = [
    poolChannel({
      id: 9,
      name: 'Claude Pool',
      models: 'claude-sonnet-4-5',
      setting: JSON.stringify({ task_plugin_key: 'claude' }),
    }),
  ]
  credentials = {
    9: [{ index: 0, label: 'max@example.com', account_id: 'acct-max' }],
  }
  keyStatuses = { 9: [{ index: 0, status: 1 }] }
  const user = userEvent.setup()
  await renderPool()

  expect(await screen.findByText('Claude Pool')).toBeVisible()
  expect(await screen.findByText('max@example.com')).toBeVisible()
  expect(screen.getByRole('heading', { name: 'Account pool' })).toBeVisible()
  expect(screen.queryByRole('button', { name: 'Batch import' })).toBeNull()

  await user.click(screen.getAllByRole('button', { name: 'Add account' })[0])
  expect(
    await screen.findByRole('dialog', { name: 'Log in to Claude' })
  ).toBeVisible()
  expect(api.post).toHaveBeenCalledWith(
    '/api/channel/9/plugin_login',
    { add: true },
    expect.anything()
  )
})

test('creates a pool for the selected login provider', async () => {
  channels = []
  const user = userEvent.setup()
  await renderPool()

  await user.click(
    (await screen.findAllByRole('button', { name: 'Create pool' }))[0]
  )
  const dialog = within(
    await screen.findByRole('dialog', { name: 'Create pool' })
  )
  expect(dialog.getByLabelText('Provider')).toHaveValue('codex')
  await user.selectOptions(dialog.getByLabelText('Provider'), 'claude')
  await user.type(dialog.getByLabelText('Pool name'), 'Claude Pool')
  await user.type(dialog.getByLabelText('Models'), 'claude-sonnet-4-5')
  await user.click(dialog.getByRole('button', { name: 'Create' }))

  await waitFor(() =>
    expect(api.post).toHaveBeenCalledWith(
      '/api/channel',
      {
        mode: 'single',
        channel: {
          type: 61,
          name: 'Claude Pool',
          key: '',
          group: 'default',
          models: 'claude-sonnet-4-5',
          setting: JSON.stringify({ task_plugin_key: 'claude' }),
        },
      },
      expect.anything()
    )
  )
})

test('batch import posts pasted credentials and shows failed entries', async () => {
  const user = userEvent.setup()
  await renderPool()
  await screen.findByText('dev-a@example.com')

  await user.click(screen.getByRole('button', { name: 'Batch import' }))
  const dialog = await screen.findByRole('dialog', {
    name: 'Batch import accounts',
  })
  expect(
    within(dialog).getByText(
      'Paste accounts for Codex. One account per line: email—password—2FA secret. The server signs in and imports each account automatically.'
    )
  ).toBeVisible()
  expect(
    within(dialog).getByPlaceholderText(
      'email—password—2FA secret, one per line'
    )
  ).toBeVisible()
  await user.type(
    within(dialog).getByLabelText('Credentials'),
    'first\nbad\nsecond'
  )
  await user.click(within(dialog).getByRole('button', { name: 'Import' }))

  await waitFor(() =>
    expect(api.post).toHaveBeenCalledWith(
      '/api/channel/7/plugin_import',
      { content: 'first\nbad\nsecond' },
      expect.anything()
    )
  )
  expect(
    await within(dialog).findByText('Imported 2 of 3 accounts')
  ).toBeVisible()
  expect(within(dialog).getByText('#2: invalid credential')).toBeVisible()
  expect(
    screen.getByRole('dialog', { name: 'Batch import accounts' })
  ).toBeVisible()
})

test('a fully successful batch import closes the dialog and refreshes the pool', async () => {
  importResult = {
    total: 1,
    created: 1,
    failed: 0,
    items: [{ index: 1, label: 'new@example.com', account_id: 'acct-new' }],
  }
  vi.mocked(api.get).mockClear()
  const user = userEvent.setup()
  await renderPool()
  await screen.findByText('dev-a@example.com')
  vi.mocked(api.get).mockClear()

  await user.click(screen.getByRole('button', { name: 'Batch import' }))
  const dialog = await screen.findByRole('dialog', {
    name: 'Batch import accounts',
  })
  await user.type(within(dialog).getByLabelText('Credentials'), 'new')
  await user.click(within(dialog).getByRole('button', { name: 'Import' }))

  await waitFor(() =>
    expect(
      screen.queryByRole('dialog', { name: 'Batch import accounts' })
    ).toBeNull()
  )
  await waitFor(() =>
    expect(api.get).toHaveBeenCalledWith('/api/channel/', expect.anything())
  )
})
