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
import { CHANNEL_STATUS } from '@/features/channels/constants'
import { parseChannelSettings } from '@/features/channels/lib/channel-utils'
import type { PluginCredentialSummary } from '@/features/channels/lib/plugin-login'
import type {
  Channel,
  ChannelBalanceResult,
  ChannelBalanceWindow,
  KeyStatus,
} from '@/features/channels/types'

import { POOL_CHANNEL_TYPE } from '../constants'
import type { PoolAccount } from '../types'

/** The provider plugin bound to a task plugin channel, when it is a pool. */
export function poolChannelPluginKey(
  channel: Pick<Channel, 'type' | 'setting'>
): string | undefined {
  if (channel.type !== POOL_CHANNEL_TYPE) return undefined
  const key = parseChannelSettings(channel.setting).task_plugin_key?.trim()
  return key || undefined
}

/** A task plugin channel whose provider plugin supports account login. */
export function isPoolChannel(
  channel: Pick<Channel, 'type' | 'setting'>,
  pluginKeys?: ReadonlySet<string>
): boolean {
  const key = poolChannelPluginKey(channel)
  if (!key) return false
  return pluginKeys ? pluginKeys.has(key) : true
}

export function parseChannelStatusReason(
  otherInfo: string | null | undefined
): string | undefined {
  if (!otherInfo) return undefined
  try {
    const parsed = JSON.parse(otherInfo) as { status_reason?: unknown }
    if (typeof parsed.status_reason !== 'string') return undefined
    return parsed.status_reason.trim() || undefined
  } catch {
    return undefined
  }
}

function poolBalanceFor(
  channel: Channel,
  index: number
): ChannelBalanceResult | undefined {
  const detail = channel.balance_detail
  if (!detail) return undefined
  const keyed = detail.keys?.[String(index)]
  if (keyed) return keyed
  return index === 0 ? detail : undefined
}

/**
 * Merges a pool channel's credentials, key statuses and balance readings into
 * one list of accounts. A single-key channel holds its one account at index 0.
 */
export function buildPoolAccounts(params: {
  channel: Channel
  credentials: PluginCredentialSummary[]
  keyStatuses?: KeyStatus[]
}): PoolAccount[] {
  const isMultiKey = params.channel.channel_info?.is_multi_key === true
  const credentials = params.credentials
  const keyStatuses = params.keyStatuses ?? []
  if (credentials.length === 0 && keyStatuses.length === 0) return []

  const credentialByIndex = new Map(
    credentials.map((credential) => [credential.index, credential])
  )
  const statusByIndex = new Map(
    keyStatuses.map((keyStatus) => [keyStatus.index, keyStatus])
  )
  const indices = new Set<number>()
  for (const credential of credentials) indices.add(credential.index)
  for (const keyStatus of keyStatuses) indices.add(keyStatus.index)
  if (!isMultiKey) indices.add(0)

  const accounts: PoolAccount[] = []
  for (const index of [...indices].sort((left, right) => left - right)) {
    const credential = credentialByIndex.get(index)
    const keyStatus = statusByIndex.get(index)
    const needsLogin = credential?.needs_login === true
    let status = params.channel.status
    let reason = parseChannelStatusReason(params.channel.other_info)
    if (isMultiKey) {
      status =
        keyStatus?.status ??
        (needsLogin ? CHANNEL_STATUS.AUTO_DISABLED : CHANNEL_STATUS.ENABLED)
      reason = keyStatus?.reason?.trim() || undefined
    }
    const balance = poolBalanceFor(params.channel, index)
    const label =
      credential?.label?.trim() ||
      credential?.account_id?.trim() ||
      keyStatus?.key_preview?.trim() ||
      `#${index + 1}`
    accounts.push({
      index,
      label,
      accountId: credential?.account_id,
      needsLogin,
      credentialExpiresAt: credential?.expires_at || undefined,
      status,
      reason,
      disabledTime: keyStatus?.disabled_time,
      unlimited: balance?.unlimited === true,
      windows: balance?.windows ?? [],
      balanceError: balance?.error?.trim() || undefined,
      subscriptionExpiresAt: credential?.subscription_expires_at || undefined,
    })
  }
  return accounts
}

/** How much of a quota window is left, in whole percent clamped to 0..100. */
export function windowRemainingPercent(window: ChannelBalanceWindow): number {
  if (!(window.limit > 0)) return 0
  return Math.max(
    0,
    Math.min(
      100,
      Math.round(((window.limit - window.used) / window.limit) * 100)
    )
  )
}

/** Whole days until a unix-seconds timestamp, rounded up; 0 once it has passed. */
export function remainingDays(
  timestamp: number,
  now: number = Date.now()
): number {
  return Math.max(0, Math.ceil((timestamp * 1000 - now) / 86_400_000))
}

/** Formats a unix-seconds timestamp in the given Intl locale. */
export function formatPoolTime(
  timestamp: number | null | undefined,
  locale?: string,
  options?: Intl.DateTimeFormatOptions
): string {
  if (!timestamp) return ''
  return new Intl.DateTimeFormat(locale, {
    month: 'numeric',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
    ...options,
  }).format(new Date(timestamp * 1000))
}
