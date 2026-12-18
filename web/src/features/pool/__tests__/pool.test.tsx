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

async function renderPool() {
  const router = createRouter({
    routeTree: createRootRoute({ component: PoolPage }),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  return render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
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
  expect(
    screen.queryByRole('button', { name: 'Sequential sign-in' })
  ).toBeNull()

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

test('sequential sign-in rejects credential lines and previews only new email addresses', async () => {
  const user = userEvent.setup()
  await renderPool()
  await screen.findByText('dev-a@example.com')
  await user.click(screen.getByRole('button', { name: 'Sequential sign-in' }))
  const field = screen.getByLabelText('Email list')
  await user.click(field)
  await user.paste('test@example.com----invalid----invalid')
  expect(field).toHaveValue('')
  expect(screen.getByRole('alert')).toHaveTextContent(
    'Paste email addresses only.'
  )
  await user.paste(
    ' dev-A@example.com \n NEW@example.com\nnew@example.com\ninvalid'
  )
  expect(screen.getByText('Ready: 1 · Duplicates skipped: 2')).toBeVisible()
  expect(screen.getByRole('alert')).toHaveTextContent('Invalid lines: 4')
  expect(
    screen.getByRole('button', { name: 'Start authorization' })
  ).toBeDisabled()
  expect(screen.getByText('new@example.com')).toBeVisible()
})

async function openQueue() {
  const user = userEvent.setup()
  await renderPool()
  await screen.findByText('dev-a@example.com')
  await user.click(screen.getByRole('button', { name: 'Sequential sign-in' }))
  await user.click(screen.getByLabelText('Email list'))
  await user.paste('first@example.com\nsecond@example.com')
  return user
}

test('a confirmed email advances to a fresh device flow and cancel pauses the queue', async () => {
  const user = await openQueue()
  vi.mocked(api.post).mockResolvedValueOnce({
    data: {
      success: true,
      data: {
        flow: 'first',
        step: {
          type: 'done',
          credential: { index: 2, label: 'FIRST@example.com' },
        },
      },
    },
  })
  await user.click(screen.getByRole('button', { name: 'Start authorization' }))
  expect(await screen.findByText('2 / 2 · second@example.com')).toBeVisible()
  expect(await screen.findByText('ABCD-EFGH')).toBeVisible()
  expect(
    vi
      .mocked(api.post)
      .mock.calls.filter(([url]) => url.endsWith('/plugin_login'))
      .map(([, body]) => body)
  ).toEqual([{ add: true }, { add: true }])
  await user.click(screen.getByRole('button', { name: 'Cancel' }))
  expect(screen.getByText('Success 1')).toBeVisible()
  expect(screen.getByText('Pending 1')).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Continue' }))
  expect(await screen.findByText('2 / 2 · second@example.com')).toBeVisible()
})

test('a different provider email pauses for review without counting the intended email as successful', async () => {
  const user = await openQueue()
  vi.mocked(api.post).mockResolvedValueOnce({
    data: {
      success: true,
      data: {
        flow: 'first',
        step: {
          type: 'done',
          credential: { index: 2, label: 'other@example.com' },
        },
      },
    },
  })
  await user.click(screen.getByRole('button', { name: 'Start authorization' }))
  expect(await screen.findByRole('alert')).toHaveTextContent(
    'other@example.com'
  )
  expect(screen.getByText('Success 0')).toBeVisible()
  expect(screen.getByText('Check account 1')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Continue' })).toBeVisible()
  await user.click(
    screen.getByRole('button', { name: 'Retry first@example.com' })
  )
  expect(await screen.findByText('1 / 2 · first@example.com')).toBeVisible()
})

test('deferred failures can be retried without repeating successful accounts', async () => {
  const user = await openQueue()
  vi.mocked(api.post).mockRejectedValueOnce(new Error('Unavailable'))
  await user.click(screen.getByRole('button', { name: 'Start authorization' }))
  vi.mocked(api.post).mockResolvedValueOnce({
    data: {
      success: true,
      data: {
        flow: 'second',
        step: {
          type: 'done',
          credential: { index: 2, label: 'second@example.com' },
        },
      },
    },
  })
  await user.click(await screen.findByRole('button', { name: 'Retry later' }))
  expect(await screen.findByText('Failed 1')).toBeVisible()
  expect(screen.getByText('Success 1')).toBeVisible()
  vi.mocked(api.post).mockResolvedValueOnce({
    data: {
      success: true,
      data: {
        flow: 'retry',
        step: {
          type: 'done',
          credential: { index: 3, label: 'first@example.com' },
        },
      },
    },
  })
  await user.click(screen.getByRole('button', { name: 'Retry failed' }))
  expect(await screen.findByText('Success 2')).toBeVisible()
  expect(screen.queryByRole('button', { name: 'Retry failed' })).toBeNull()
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
