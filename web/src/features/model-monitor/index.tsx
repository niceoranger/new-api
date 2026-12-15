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
import { Radar } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { Badge } from '@/components/ui/badge'
import { Skeleton } from '@/components/ui/skeleton'
import { toIntlLocale } from '@/i18n/languages'
import { api } from '@/lib/api'
import { formatNumber, formatPercent } from '@/lib/format'
import { ROLE } from '@/lib/roles'
import { requireServerSuccess } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { PelicanPanel } from './components/PelicanPanel'
import { PelicanUpstreamPanel } from './components/PelicanUpstreamPanel'

interface ModelHealth {
  model_name: string
  requests: number
  successes: number
  avg_latency_seconds?: number
  avg_latency_ms: number
}

async function getModelHealth(): Promise<ModelHealth[]> {
  const res = await api.get<{
    success: boolean
    message?: string
    data?: ModelHealth[]
  }>('/api/channels/model-status', { disableDuplicate: true })
  const body = requireServerSuccess(res.data)
  return body.data ?? []
}

function formatModelLatency(row: ModelHealth): string {
  const seconds =
    typeof row.avg_latency_seconds === 'number'
      ? row.avg_latency_seconds
      : row.avg_latency_ms / 1000
  if (row.successes <= 0) return '—'
  if (seconds <= 0) return '< 1 s'
  return `${seconds.toFixed(1)} s`
}

export function ModelMonitor() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const user = useAuthStore((state) => state.auth.user)
  const query = useQuery({
    queryKey: ['model-monitor', user?.id],
    queryFn: getModelHealth,
    enabled: !!user,
    refetchInterval: 60_000,
  })
  if (!user) return null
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
        {t('modelMonitor.empty')}
      </p>
    )
  } else {
    body = (
      <div className='overflow-x-auto'>
        <table className='w-full min-w-[620px] border-collapse text-sm'>
          <thead>
            <tr className='text-muted-foreground border-border border-b text-left text-xs'>
              <th className='px-4 py-2.5 font-medium'>{t('Model')}</th>
              <th className='px-4 py-2.5 font-medium'>
                {t('modelMonitor.requests')}
              </th>
              <th className='px-4 py-2.5 font-medium'>
                {t('modelMonitor.successRate')}
              </th>
              <th className='px-4 py-2.5 font-medium'>
                {t('modelMonitor.latency')}
              </th>
            </tr>
          </thead>
          <tbody>
            {rows.map((row) => {
              const rate =
                row.requests > 0 ? (row.successes / row.requests) * 100 : null
              return (
                <tr
                  key={row.model_name}
                  className='border-border/60 border-b last:border-0'
                >
                  <td className='text-foreground px-4 py-2.5 font-mono text-xs'>
                    {row.model_name}
                  </td>
                  <td className='text-muted-foreground px-4 py-2.5 tabular-nums'>
                    {formatNumber(row.requests, locale)}
                  </td>
                  <td className='px-4 py-2.5'>
                    {rate === null ? (
                      <span className='text-muted-foreground'>—</span>
                    ) : (
                      <Badge variant={rate >= 95 ? 'default' : 'warning'}>
                        {formatPercent(rate)}
                      </Badge>
                    )}
                  </td>
                  <td className='text-muted-foreground px-4 py-2.5 tabular-nums'>
                    {formatModelLatency(row)}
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
      <SectionPageLayout.Title>{t('Model Monitor')}</SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <PelicanPanel
          key={user.id}
          userId={user.id}
          isRoot={user.role === ROLE.SUPER_ADMIN}
        />
        <PelicanUpstreamPanel />
        <section className='mt-7 space-y-3'>
          <h2 className='flex items-center gap-2 font-semibold'>
            <Radar className='size-4' aria-hidden='true' />
            {t('modelMonitor.windowHint')}
          </h2>
          <p className='text-muted-foreground text-xs'>
            {t('modelMonitor.desc')}
          </p>
          <div className='bg-card border-border overflow-hidden rounded-xl border'>
            {body}
          </div>
        </section>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
