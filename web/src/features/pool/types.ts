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
import type { ChannelBalanceWindow } from '@/features/channels/types'

export type PoolAccount = {
  index: number
  label: string
  accountId?: string
  needsLogin: boolean
  credentialExpiresAt?: number
  /** 1: enabled, 2: manually disabled, 3: automatically disabled. */
  status: number
  reason?: string
  disabledTime?: number
  unlimited: boolean
  windows: ChannelBalanceWindow[]
  balanceError?: string
  /** When the account's paid subscription ends, in unix seconds. */
  subscriptionExpiresAt?: number
}

export type PoolLoginTarget = {
  channelId: number
  keyIndex: number | null
  add: boolean
  /** The gateway signs in itself, for a plugin whose accounts it can sign in to. */
  server: boolean
}
