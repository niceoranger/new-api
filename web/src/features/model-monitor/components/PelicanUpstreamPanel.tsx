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
import { Satellite } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { toIntlLocale } from '@/i18n/languages'
import { getServerErrorMessage } from '@/lib/server-error-message'
import { getSafeHttpUrl } from '@/lib/url'

import { getPelican, type UpstreamSnapshot } from '../api'
import { checkTime } from '../lib/pelican-result'
import { PelicanUpstreamCard } from './PelicanUpstreamCard'

export function PelicanUpstreamPanel() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const query = useQuery({
    queryKey: ['pelican', 'upstream'],
    queryFn: ({ signal }) => getPelican<UpstreamSnapshot>('/upstream', signal),
    refetchInterval: 10 * 60_000,
    retry: false,
    meta: { errorToast: false },
  })
  const snapshot = query.isSuccess ? query.data : undefined
  const safeSourceUrl = getSafeHttpUrl(snapshot?.source.url)
  return (
    <section
      aria-label={t('Pelican test')}
      className='mt-7 flex flex-col gap-3'
    >
      <header className='flex flex-wrap items-center justify-between gap-3'>
        <div className='flex flex-wrap items-center gap-2'>
          <h2 className='flex items-center gap-2 text-lg font-semibold'>
            <Satellite className='size-4' aria-hidden='true' />
            {t('Pelican test')}
          </h2>
          {snapshot && (
            <StatusBadge
              role='status'
              copyable={false}
              showDot
              variant={snapshot.stale ? 'warning' : 'neutral'}
              label={snapshot.stale ? t('May be outdated') : t('Up to date')}
            />
          )}
        </div>
        {snapshot && (
          <p className='text-muted-foreground text-xs tabular-nums'>
            {t('Data refreshed')} · {checkTime(snapshot.fetched_at, locale)}
          </p>
        )}
      </header>
      <p className='text-muted-foreground text-sm'>
        {t(
          'At scheduled times, each account in turn uses the same prompt to generate an animation of a pelican riding a bicycle.'
        )}
      </p>
      {query.isPending && <LoadingState className='min-h-32' />}
      {query.isError && (
        <ErrorState
          className='min-h-32'
          description={getServerErrorMessage(query.error)}
          onRetry={() => void query.refetch()}
        />
      )}
      {snapshot && !snapshot.monitors.length && (
        <EmptyState
          bordered
          icon={Satellite}
          className='min-h-32'
          title={t('No Pelican test results yet')}
        />
      )}
      {snapshot && snapshot.monitors.length > 0 && (
        <>
          <div
            role='list'
            className='flex min-w-0 flex-col divide-y overflow-hidden rounded-xl border'
          >
            {snapshot.monitors.map((monitor) => (
              <PelicanUpstreamCard key={monitor.id} monitor={monitor} />
            ))}
          </div>
          <p className='text-muted-foreground flex flex-wrap items-center gap-1 text-xs'>
            {t('Source')}
            {safeSourceUrl ? (
              <a
                href={safeSourceUrl}
                target='_blank'
                rel='noopener noreferrer'
                className='text-foreground underline underline-offset-2'
              >
                {snapshot.source.name}
              </a>
            ) : (
              <span className='text-foreground'>{snapshot.source.name}</span>
            )}
          </p>
        </>
      )}
    </section>
  )
}
