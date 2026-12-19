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
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { ArrowRight } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { LoadingState } from '@/components/loading-state'
import { buttonVariants } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import { getPluginCredentials } from '../../api'
import { CHANNEL_STATUS } from '../../constants'
import { channelsQueryKeys } from '../../lib/channel-actions'
import type { Channel } from '../../types'

export function ChannelPoolSummary(props: { channel: Channel | null }) {
  const { t, i18n } = useTranslation()
  const channel = props.channel
  const info = channel?.channel_info
  // Only single-key channels need a lookup to distinguish an empty pool from
  // one saved account. Multi-key channels already include the status map.
  const credentials = useQuery({
    queryKey: channelsQueryKeys.pluginCredentials(channel?.id ?? 0),
    queryFn: () => getPluginCredentials(channel?.id ?? 0),
    enabled: !!channel && !info?.is_multi_key,
    meta: { errorToast: false },
  })

  if (!channel) {
    return (
      <p className='text-muted-foreground text-sm'>
        {t('Save the channel to manage accounts in the pool.')}
      </p>
    )
  }

  let summary: ReactNode
  if (!info?.is_multi_key && credentials.isPending) {
    summary = <LoadingState inline size='sm' />
  } else if (!info?.is_multi_key && credentials.isError) {
    summary = t('Failed to load credentials')
  } else {
    const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
    const items = credentials.data ?? []
    let total = items.length
    let available = items.filter((item) => !item.needs_login).length
    if (info?.is_multi_key) {
      total = info.multi_key_size
      const disabled = Object.values(info.multi_key_status_list ?? {}).filter(
        (status) => status !== CHANNEL_STATUS.ENABLED
      ).length
      available = Math.max(0, total - disabled)
    }
    summary = t('Accounts: {{total}} · Available: {{available}}', {
      total: formatNumber(total, locale),
      available: formatNumber(
        channel.status === CHANNEL_STATUS.ENABLED ? available : 0,
        locale
      ),
    })
  }

  return (
    <div className='flex flex-wrap items-center justify-between gap-2'>
      <div className='text-muted-foreground text-sm tabular-nums'>
        {summary}
      </div>
      <Link
        to='/pool'
        search={{ channelId: channel.id }}
        className={buttonVariants({ variant: 'outline', size: 'sm' })}
      >
        {t('Manage in pool')}
        <ArrowRight aria-hidden='true' data-icon='inline-end' />
      </Link>
    </div>
  )
}
