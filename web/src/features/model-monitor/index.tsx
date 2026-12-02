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

import { SectionPageLayout } from '@/components/layout'
import { Badge } from '@/components/ui/badge'
import { Skeleton } from '@/components/ui/skeleton'
import { api } from '@/lib/api'
import { formatNumber, formatPercent } from '@/lib/format'

interface ModelHealth {
  model_name: string
  requests: number
  successes: number
  avg_latency_ms: number
}

async function getModelHealth(): Promise<ModelHealth[]> {
  const res = await api.get<{ success: boolean; data?: ModelHealth[] }>(
    '/api/channels/model-status',
    { disableDuplicate: true }
  )
  return res.data?.data ?? []
}

export function ModelMonitor() {
  const { t } = useTranslation()
  const query = useQuery({
    queryKey: ['model-monitor'],
    queryFn: getModelHealth,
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
                    {formatNumber(row.requests)}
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
                    {row.avg_latency_ms > 0
                      ? `${row.avg_latency_ms.toFixed(1)} s`
                      : '—'}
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
    <SectionPageLayout fixedContent>
      <SectionPageLayout.Title>{t('Model Monitor')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <span className='text-muted-foreground flex items-center gap-1.5 text-xs'>
          <Radar className='size-3.5' aria-hidden='true' />
          {t('modelMonitor.windowHint')}
        </span>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='space-y-3'>
          <p className='text-muted-foreground text-xs'>
            {t('modelMonitor.desc')}
          </p>
          <div className='bg-card border-border overflow-hidden rounded-xl border'>
            {body}
          </div>
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
