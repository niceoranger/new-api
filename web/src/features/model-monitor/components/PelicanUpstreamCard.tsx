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
import { useTranslation } from 'react-i18next'

import { StatusBadge, dotColorMap } from '@/components/status-badge'
import { Card, CardContent, CardFooter, CardHeader } from '@/components/ui/card'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import type { UpstreamMonitor } from '../api'
import {
  checkTime,
  upstreamMonitorStatus,
  upstreamStatus,
} from '../lib/pelican-result'

export function PelicanUpstreamCard(props: { monitor: UpstreamMonitor }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const monitor = props.monitor
  return (
    <Card
      size='sm'
      role='listitem'
      aria-label={`${monitor.group} · ${t('Upstream checks')}`}
      className='min-w-0'
    >
      <CardHeader>
        <div className='flex flex-wrap items-center justify-between gap-1'>
          <h3 className='font-semibold wrap-anywhere'>{monitor.group}</h3>
          <StatusBadge
            type='text'
            showDot
            copyable={false}
            {...upstreamMonitorStatus(monitor, t)}
          />
        </div>
        <p className='text-muted-foreground text-xs'>{monitor.mode}</p>
      </CardHeader>
      <CardContent>
        <ul className='flex flex-col gap-2' aria-label={t('Models')}>
          {monitor.models.map((check) => (
            <li
              key={check.id ?? `${check.model}/${check.completed_at}`}
              className='flex flex-col gap-0.5'
            >
              <div className='flex flex-wrap items-center justify-between gap-x-3 gap-y-1'>
                <span className='font-mono text-xs wrap-anywhere'>
                  {check.model}
                  <span className='text-muted-foreground'>
                    {' '}
                    · {check.reasoning_effort}
                  </span>
                </span>
                <StatusBadge
                  type='text'
                  showDot
                  copyable={false}
                  {...upstreamStatus(check, t)}
                />
              </div>
              <p className='text-muted-foreground text-xs tabular-nums'>
                {t('Last check time')} · {checkTime(check.completed_at, locale)}
                {' · '}
                {formatNumber(check.duration_ms, locale)} ms
              </p>
              {check.error && (
                <p className='text-destructive text-xs wrap-anywhere'>
                  {check.error}
                </p>
              )}
            </li>
          ))}
        </ul>
      </CardContent>
      <CardFooter className='text-muted-foreground flex-col items-start gap-1 text-xs'>
        {t('Recent checks')}
        <ol
          className='flex flex-wrap gap-1 tabular-nums'
          aria-label={t('Recent checks')}
        >
          {!monitor.recent.length && <li>—</li>}
          {monitor.recent.map((check) => {
            const status = upstreamStatus(check, t)
            const description = `${check.model} · ${checkTime(check.completed_at, locale)} · ${status.label}`
            return (
              <li
                key={check.id ?? `${check.model}/${check.completed_at}`}
                title={description}
                className={cn(
                  'bg-background grid size-5 place-items-center rounded border',
                  status.variant === 'danger' && 'border-destructive/40'
                )}
              >
                <span
                  aria-hidden='true'
                  className={cn(
                    'size-2 rounded-full',
                    dotColorMap[status.variant]
                  )}
                />
                <span className='sr-only'>{description}</span>
              </li>
            )
          })}
        </ol>
      </CardFooter>
    </Card>
  )
}
