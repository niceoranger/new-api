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
import { Bike } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { getPelican, type Snapshot } from '../api'
import { checkStatus, targetKey } from '../lib/pelican-result'
import { PelicanCard } from './PelicanCard'
import { PelicanComparison } from './PelicanComparison'
import { PelicanControls } from './PelicanControls'

export function PelicanPanel(props: { userId: number; isRoot: boolean }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [selected, setSelected] = useState('')
  const query = useQuery({
    queryKey: ['pelican', props.userId, 'checks'],
    queryFn: ({ signal }) => getPelican<Snapshot>('', signal),
    refetchInterval: (q) => (q.state.data?.running ? 3000 : 15000),
    retry: false,
    meta: { errorToast: false },
  })
  const snapshot = query.isSuccess ? query.data : undefined
  const rows = snapshot?.rows ?? []
  const primary = rows.find((row) => targetKey(row) === selected)
  const counts = new Map<string, number>()
  for (const row of rows) {
    const { label } = checkStatus(row, t)
    counts.set(label, (counts.get(label) ?? 0) + 1)
  }

  return (
    <section aria-label={t('Pelican checks')} className='flex flex-col gap-3'>
      <header className='flex flex-wrap items-center justify-between gap-3'>
        <div className='flex flex-wrap items-center gap-2'>
          <h2 className='flex items-center gap-2 font-semibold'>
            <Bike className='size-4' aria-hidden='true' />
            {t('Pelican checks')}
          </h2>
          {snapshot && (
            <StatusBadge
              role='status'
              copyable={false}
              showDot
              variant={snapshot.running ? 'info' : 'neutral'}
              label={snapshot.running ? t('Running') : t('Idle')}
            />
          )}
        </div>
        {props.isRoot && (
          <PelicanControls
            userId={props.userId}
            running={!!snapshot?.running}
          />
        )}
      </header>
      <p className='text-muted-foreground text-sm'>
        {t(
          'Models draw a pelican riding a bicycle in animated SVG. Scores alone cannot confirm a model change.'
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
      {snapshot && !rows.length && (
        <EmptyState
          bordered
          icon={Bike}
          className='min-h-32'
          title={snapshot.running ? t('Running') : t('No checks yet')}
        />
      )}
      {rows.length > 0 && (
        <>
          <div
            role='status'
            className='text-muted-foreground flex flex-wrap gap-x-4 gap-y-1 text-xs'
          >
            {[...counts].map(([label, count]) => (
              <span key={label}>
                <strong className='text-foreground tabular-nums'>
                  {formatNumber(count, locale)}
                </strong>{' '}
                {label}
              </span>
            ))}
          </div>
          <div className='grid grid-cols-[repeat(auto-fill,minmax(min(100%,20rem),1fr))] gap-3'>
            {rows.map((row) => (
              <PelicanCard
                key={targetKey(row)}
                row={row}
                onCompare={() => setSelected(targetKey(row))}
              />
            ))}
          </div>
        </>
      )}
      {primary && (
        <PelicanComparison
          userId={props.userId}
          primary={primary}
          rows={rows}
          onClose={() => setSelected('')}
        />
      )}
    </section>
  )
}
