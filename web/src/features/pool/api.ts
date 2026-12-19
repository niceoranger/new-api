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
import {
  getChannel,
  getChannels,
  getMultiKeyStatus,
} from '@/features/channels/api'
import type { Channel, KeyStatus } from '@/features/channels/types'
import { requireServerSuccess } from '@/lib/server-error-message'

import { POOL_CHANNEL_TYPE } from './constants'
import { poolChannelPluginKey } from './lib/pool-accounts'

const PAGE_SIZE = 100
const MAX_PAGES = 20
const KEY_PAGE_SIZE = 500

/** A direct link should not load every pool or depend on the channel list page limit. */
export async function listPoolChannels(channelId?: number): Promise<Channel[]> {
  if (channelId !== undefined) {
    const channel = requireServerSuccess(await getChannel(channelId)).data
    return channel && poolChannelPluginKey(channel) ? [channel] : []
  }
  const channels: Channel[] = []
  for (let page = 1; page <= MAX_PAGES; page++) {
    const response = requireServerSuccess(
      await getChannels({
        p: page,
        page_size: PAGE_SIZE,
        type: POOL_CHANNEL_TYPE,
        id_sort: true,
      })
    )
    const items = response.data?.items ?? []
    for (const channel of items) {
      if (poolChannelPluginKey(channel)) channels.push(channel)
    }
    if (items.length < PAGE_SIZE) break
  }
  return channels
}

/** Every credential line's status on a multi-key pool channel. */
export async function listMultiKeyStatuses(
  channelId: number
): Promise<KeyStatus[]> {
  const keys: KeyStatus[] = []
  let page = 1
  let totalPages = 1
  do {
    const response = requireServerSuccess(
      await getMultiKeyStatus(channelId, page, KEY_PAGE_SIZE)
    )
    const data = response.data
    if (!data) break
    keys.push(...data.keys)
    totalPages = data.total_pages
    page++
  } while (page <= totalPages)
  return keys
}
