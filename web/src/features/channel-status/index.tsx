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
import { Activity } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { Badge } from '@/components/ui/badge'
import { Skeleton } from '@/components/ui/skeleton'
import { toIntlLocale } from '@/i18n/languages'
import { api } from '@/lib/api'
import { formatNumber, formatPercent, formatTimestamp } from '@/lib/format'
import { requireServerSuccess } from '@/lib/server-error-message'

interface ChannelHealth {
  id: number
  name: string
  status: number
  response_time: number
  test_time: number
  success_rate?: number | null
  requests?: number
  successes?: number
}

async function getChannelStatus(): Promise<ChannelHealth[]> {
  const res = await api.get<{
    success: boolean
    message?: string
    data?: ChannelHealth[]
  }>('/api/channels/status', { disableDuplicate: true })
  const body = requireServerSuccess(res.data)
  return body.data ?? []
}

function StatusCell(props: { status: number }) {
  const { t } = useTranslation()
  if (props.status === 1) {
    return <Badge>{t('channelStatus.enabled')}</Badge>
  }
  if (props.status === 3) {
    return <Badge variant='warning'>{t('channelStatus.autoDisabled')}</Badge>
  }
  return <Badge variant='secondary'>{t('channelStatus.disabled')}</Badge>
}

export function ChannelStatus() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const query = useQuery({
    queryKey: ['channel-status'],
    queryFn: getChannelStatus,
    refetchInterval: 60_000,
  })
  const rows = query.data ?? []

  let body
  if (query.isLoading) {
    body = (
      <div className='space-y-2 p-4'>
        <Skeleton className='h-8 w-full' />
        <Skeleton className='h-8 w-full' />
      </div>
    )
  } else if (query.isError) {
    body = <ErrorState onRetry={() => void query.refetch()} />
  } else if (rows.length === 0) {
    body = (
      <p className='text-muted-foreground px-4 py-16 text-center text-sm'>
        {t('channelStatus.empty')}
      </p>
    )
  } else {
    body = (
      <div className='overflow-x-auto'>
        <table className='w-full min-w-[680px] border-collapse text-sm'>
          <thead>
            <tr className='text-muted-foreground border-border border-b text-left text-xs'>
              <th className='px-4 py-2.5 font-medium'>
                {t('channelStatus.name')}
              </th>
              <th className='px-4 py-2.5 font-medium'>{t('Status')}</th>
              <th className='px-4 py-2.5 font-medium'>
                {t('channelStatus.latency')}
              </th>
              <th className='px-4 py-2.5 font-medium'>
                {t('channelStatus.successRate')}
              </th>
              <th className='px-4 py-2.5 font-medium'>
                {t('channelStatus.lastCheck')}
              </th>
            </tr>
          </thead>
          <tbody>
            {rows.map((row) => {
              const requests = row.requests ?? 0
              const successes = row.successes ?? 0
              let rate: number | null = null
              if (typeof row.success_rate === 'number') {
                rate = row.success_rate
              } else if (requests > 0) {
                rate = (successes / requests) * 100
              }
              return (
                <tr
                  key={row.id}
                  className='border-border/60 hover:bg-muted/30 border-b last:border-0'
                >
                  <td className='text-foreground px-4 py-2.5 font-medium'>
                    {row.name}
                  </td>
                  <td className='px-4 py-2.5'>
                    <StatusCell status={row.status} />
                  </td>
                  <td className='text-muted-foreground px-4 py-2.5 tabular-nums'>
                    {row.response_time > 0 ? `${row.response_time} ms` : '—'}
                  </td>
                  <td className='px-4 py-2.5 tabular-nums'>
                    {rate === null ? (
                      <span className='text-muted-foreground'>—</span>
                    ) : (
                      <span
                        className={
                          rate >= 95
                            ? 'text-primary font-medium'
                            : 'text-foreground font-medium'
                        }
                      >
                        {formatPercent(rate)}
                        {requests > 0 && (
                          <span className='text-muted-foreground ml-1 text-[11px]'>
                            ({formatNumber(requests, locale)})
                          </span>
                        )}
                      </span>
                    )}
                  </td>
                  <td className='text-muted-foreground px-4 py-2.5 text-xs whitespace-nowrap'>
                    {row.test_time ? formatTimestamp(row.test_time) : '—'}
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
    )
  }

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Channel Status')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <span className='text-muted-foreground flex items-center gap-1.5 text-xs'>
          <Activity className='size-3.5' aria-hidden='true' />
          {t('channelStatus.windowHint')}
        </span>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='bg-card border-border overflow-hidden rounded-xl border'>
          {body}
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
