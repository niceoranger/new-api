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
export const POOL_CHANNEL_TYPE = 61
export const DEFAULT_POOL_PLUGIN_KEY = 'codex'

export const poolQueryKeys = {
  all: ['account-pool'] as const,
  channels: (channelId?: number) =>
    channelId === undefined
      ? ([...poolQueryKeys.all, 'channels'] as const)
      : ([...poolQueryKeys.all, 'channels', channelId] as const),
  credentials: (channelId: number) =>
    [...poolQueryKeys.all, 'channel', channelId, 'credentials'] as const,
  keyStatus: (channelId: number) =>
    [...poolQueryKeys.all, 'channel', channelId, 'key_status'] as const,
}
