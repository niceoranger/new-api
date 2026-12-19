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
import { expect, test } from 'vitest'

import { CHANNEL_STATUS } from '@/features/channels/constants'
import { channelSchema } from '@/features/channels/types'

import {
  buildPoolAccounts,
  isPoolChannel,
  remainingDays,
  windowRemainingPercent,
} from '../pool-accounts'

function poolChannel(overrides: Record<string, unknown> = {}) {
  return channelSchema.parse({
    id: 7,
    type: 61,
    key: '',
    name: 'Main Pool',
    status: CHANNEL_STATUS.ENABLED,
    created_time: 1,
    test_time: 0,
    response_time: 0,
    balance_updated_time: 0,
    setting: JSON.stringify({ task_plugin_key: 'codex' }),
    ...overrides,
  })
}

test('task plugin channels bound to a provider plugin are pool channels', () => {
  expect(isPoolChannel(poolChannel())).toBe(true)
  expect(
    isPoolChannel(
      poolChannel({ setting: JSON.stringify({ task_plugin_key: 'claude' }) })
    )
  ).toBe(true)
  expect(
    isPoolChannel(
      poolChannel({ setting: JSON.stringify({ task_plugin_key: '' }) })
    )
  ).toBe(false)
  expect(isPoolChannel(poolChannel({ setting: JSON.stringify({}) }))).toBe(
    false
  )
  expect(isPoolChannel(poolChannel({ type: 1 }))).toBe(false)
  expect(isPoolChannel(poolChannel({ setting: null }))).toBe(false)
  expect(isPoolChannel(poolChannel(), new Set(['claude']))).toBe(false)
  expect(
    isPoolChannel(
      poolChannel({ setting: JSON.stringify({ task_plugin_key: 'claude' }) }),
      new Set(['claude', 'copilot'])
    )
  ).toBe(true)
})

test('an empty pool has no accounts', () => {
  expect(
    buildPoolAccounts({ channel: poolChannel(), credentials: [] })
  ).toEqual([])
})

test('a single-key channel reads its status, reason and quota', () => {
  const accounts = buildPoolAccounts({
    channel: poolChannel({
      status: CHANNEL_STATUS.AUTO_DISABLED,
      other_info: JSON.stringify({ status_reason: 'Rate limit reached' }),
      balance_detail: {
        windows: [
          {
            name: { en: '5-hour window', zh: '5 小时窗口' },
            used: 35,
            limit: 100,
            unit: '%',
            resetAt: 1700000000,
          },
        ],
      },
    }),
    credentials: [
      {
        index: 0,
        label: 'dev@example.com',
        account_id: 'acct-1',
        subscription_expires_at: 1_800_000_000,
      },
    ],
  })

  expect(accounts).toEqual([
    {
      index: 0,
      label: 'dev@example.com',
      accountId: 'acct-1',
      needsLogin: false,
      status: CHANNEL_STATUS.AUTO_DISABLED,
      reason: 'Rate limit reached',
      disabledTime: undefined,
      unlimited: false,
      windows: [
        {
          name: { en: '5-hour window', zh: '5 小时窗口' },
          used: 35,
          limit: 100,
          unit: '%',
          resetAt: 1700000000,
        },
      ],
      balanceError: undefined,
      subscriptionExpiresAt: 1_800_000_000,
    },
  ])
})

test('a multi-key channel merges each credential with its key status and quota', () => {
  const accounts = buildPoolAccounts({
    channel: poolChannel({
      channel_info: {
        is_multi_key: true,
        multi_key_size: 2,
        multi_key_polling_index: 0,
        multi_key_mode: 'random',
      },
      balance_detail: {
        keys: {
          '0': {
            windows: [{ name: '5-hour window', used: 100, limit: 100 }],
          },
          '1': {
            windows: [{ name: '5-hour window', used: 5, limit: 100 }],
            error: 'usage query failed',
          },
        },
      },
    }),
    credentials: [
      { index: 0, label: 'a@example.com', account_id: 'acct-a' },
      { index: 1, label: 'b@example.com', account_id: 'acct-b' },
    ],
    keyStatuses: [
      {
        index: 0,
        status: CHANNEL_STATUS.AUTO_DISABLED,
        reason: 'ChatGPT account quota is used up',
      },
      { index: 1, status: CHANNEL_STATUS.ENABLED },
    ],
  })

  expect(accounts.map((account) => account.label)).toEqual([
    'a@example.com',
    'b@example.com',
  ])
  expect(accounts[0]).toMatchObject({
    index: 0,
    accountId: 'acct-a',
    needsLogin: false,
    status: CHANNEL_STATUS.AUTO_DISABLED,
    reason: 'ChatGPT account quota is used up',
  })
  expect(accounts[0].windows[0].used).toBe(100)
  expect(accounts[1]).toMatchObject({
    index: 1,
    needsLogin: false,
    status: CHANNEL_STATUS.ENABLED,
    balanceError: 'usage query failed',
  })
  expect(accounts[1].windows[0].used).toBe(5)
})

test('a credential that needs a login is marked disabled without a key status', () => {
  const accounts = buildPoolAccounts({
    channel: poolChannel({
      channel_info: {
        is_multi_key: true,
        multi_key_size: 1,
        multi_key_polling_index: 0,
        multi_key_mode: 'random',
      },
    }),
    credentials: [{ index: 0, needs_login: true }],
  })

  expect(accounts).toHaveLength(1)
  expect(accounts[0]).toMatchObject({
    index: 0,
    label: '#1',
    needsLogin: true,
    status: CHANNEL_STATUS.AUTO_DISABLED,
  })
})

test('window remaining percent is rounded and clamped', () => {
  expect(
    windowRemainingPercent({ name: 'window', used: 35.5, limit: 100 })
  ).toBe(65)
  expect(
    windowRemainingPercent({ name: 'window', used: 120, limit: 100 })
  ).toBe(0)
  expect(windowRemainingPercent({ name: 'window', used: -1, limit: 100 })).toBe(
    100
  )
  expect(windowRemainingPercent({ name: 'window', used: 5, limit: 0 })).toBe(0)
})

test('remaining days round up and stop at zero once the end has passed', () => {
  const now = 1_800_000_000_000
  expect(remainingDays(1_800_000_000 + 3 * 86_400, now)).toBe(3)
  // Under a day left still counts as one.
  expect(remainingDays(1_800_000_000 + 86_400 - 1, now)).toBe(1)
  expect(remainingDays(1_800_000_000, now)).toBe(0)
  expect(remainingDays(1_800_000_000 - 86_400, now)).toBe(0)
})
