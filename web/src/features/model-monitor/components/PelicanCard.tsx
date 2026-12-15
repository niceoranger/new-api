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
import { Columns2 } from 'lucide-react'
import type { ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardFooter, CardHeader } from '@/components/ui/card'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import type { PelicanRow } from '../api'
import {
  checkStatus,
  checkTime,
  hasCurrentScore,
  latency,
} from '../lib/pelican-result'

export function PelicanCard(props: {
  row: PelicanRow
  onCompare?: () => void
  children?: ReactNode
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const row = props.row
  const current = hasCurrentScore(row)
  return (
    <Card
      size='sm'
      role='article'
      aria-label={`${row.model} · ${row.group} · ${row.mode}`}
      className='min-w-0'
    >
      <CardHeader>
        <div className='flex flex-wrap items-center justify-between gap-1'>
          <h3 className='font-semibold wrap-anywhere'>{row.model}</h3>
          <StatusBadge
            type='text'
            showDot
            copyable={false}
            {...checkStatus(row, t)}
          />
        </div>
        <p className='text-muted-foreground text-xs wrap-anywhere'>
          {row.group} · {row.mode}
        </p>
      </CardHeader>
      <CardContent className='flex flex-col gap-2'>
        <dl className='flex flex-wrap justify-between gap-2 font-medium tabular-nums'>
          <div>
            <dt className='text-muted-foreground text-xs font-normal'>
              {t('Score')}
            </dt>
            <dd>{current ? `${formatNumber(row.score, locale)} / 6` : '—'}</dd>
          </div>
          <div>
            <dt className='text-muted-foreground text-xs font-normal'>
              {t('Median')}
            </dt>
            <dd>
              {current && row.baseline != null
                ? formatNumber(row.baseline, locale)
                : '—'}
            </dd>
          </div>
          <div>
            <dt className='text-muted-foreground text-xs font-normal'>
              {t('Latency')}
            </dt>
            <dd>{latency(row, locale)}</dd>
          </div>
        </dl>
        <p className='text-muted-foreground text-xs tabular-nums'>
          {t('Last check time')} · {checkTime(row.checked_at, locale)}
        </p>
        {props.children}
      </CardContent>
      {props.onCompare && (
        <CardFooter className='mt-auto flex-wrap justify-between gap-2'>
          <div className='text-muted-foreground flex flex-col gap-1 text-xs'>
            {t('Recent checks')}
            <ol className='flex flex-wrap gap-1 tabular-nums'>
              {!row.history?.length && <li>—</li>}
              {row.history?.slice(0, 6).map((sample) => {
                const status = checkStatus(sample, t)
                const value =
                  sample.status === 'complete' && sample.score != null
                    ? formatNumber(sample.score, locale)
                    : '–'
                const description = `${checkTime(sample.checked_at, locale)} · ${status.label} · ${value}`
                return (
                  <li
                    key={`${sample.checked_at}/${sample.status}/${sample.latency_ms}`}
                    title={description}
                    className={cn(
                      'bg-background grid size-5 place-items-center rounded border',
                      status.variant === 'danger' &&
                        'border-destructive/40 text-destructive'
                    )}
                  >
                    <span aria-hidden='true'>
                      {status.variant === 'danger' ? '×' : value}
                    </span>
                    <span className='sr-only'>{description}</span>
                  </li>
                )
              })}
            </ol>
          </div>
          <Button
            size='sm'
            variant='outline'
            onClick={props.onCompare}
            aria-haspopup='dialog'
          >
            <Columns2 aria-hidden='true' />
            {t('Compare checks')}
          </Button>
        </CardFooter>
      )}
    </Card>
  )
}
