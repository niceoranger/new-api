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

import { Card } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import {
  formatLatency,
  formatThroughput,
  formatUptimePct,
  getSuccessRateDotClass,
  getSuccessRateTextClass,
} from '@/features/performance-metrics/lib/format'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import type { StatusSummary } from '../types'

type KpiCardProps = {
  dotClass: string
  label: string
  value: string
  valueClassName?: string
  hint: string
  loading: boolean
}

function KpiCard(props: KpiCardProps) {
  return (
    <Card size='sm' className='gap-1.5 px-4 py-3.5 sm:px-5'>
      <div className='text-muted-foreground flex items-center gap-2 text-xs font-medium'>
        <span
          className={cn('size-2 shrink-0 rounded-full', props.dotClass)}
          aria-hidden='true'
        />
        <span className='truncate'>{props.label}</span>
      </div>
      {props.loading ? (
        <div className='space-y-2 pt-1'>
          <Skeleton className='h-7 w-24' />
          <Skeleton className='h-3.5 w-32' />
        </div>
      ) : (
        <>
          <div
            className={cn(
              'text-foreground text-2xl font-semibold tracking-tight tabular-nums',
              props.valueClassName
            )}
          >
            {props.value}
          </div>
          <p className='text-muted-foreground truncate text-xs tabular-nums'>
            {props.hint}
          </p>
        </>
      )}
    </Card>
  )
}

type SummaryKpiGridProps = {
  summary: StatusSummary
  windowLabel: string
  loading: boolean
}

export function SummaryKpiGrid(props: SummaryKpiGridProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const summary = props.summary

  const overallRate = summary.overallRate
  const hasRate = overallRate !== null
  const rateValue = overallRate !== null ? formatUptimePct(overallRate) : '—'
  const rateDot =
    overallRate !== null
      ? getSuccessRateDotClass(overallRate)
      : 'bg-muted-foreground/45'
  const rateTextClass =
    overallRate !== null
      ? getSuccessRateTextClass(overallRate)
      : 'text-muted-foreground'

  let rateHint = t('No traffic in this window')
  if (hasRate) {
    rateHint =
      summary.activeModels > 0
        ? t('Based on {{count}} active models', {
            count: summary.activeModels,
          })
        : props.windowLabel
  }

  const latencyValue =
    summary.avgLatencyMs > 0 ? formatLatency(summary.avgLatencyMs) : '—'
  let latencyHint = t('No traffic in this window')
  if (summary.avgLatencyMs > 0) {
    latencyHint = summary.latencyIsProbe
      ? t('Channel probe average')
      : t('Rolling window average')
  }

  const channelValue =
    summary.totalChannels > 0
      ? `${formatNumber(summary.servingChannels, locale)} / ${formatNumber(summary.totalChannels, locale)}`
      : '—'
  let channelDot = 'bg-muted-foreground/45'
  let channelTextClass = 'text-foreground'
  let channelHint = t('No data')
  if (summary.totalChannels > 0) {
    if (summary.servingChannels === 0) {
      channelDot = 'bg-red-500'
      channelTextClass = 'text-red-600 dark:text-red-400'
      channelHint = t('{{count}} auto-disabled', {
        count: summary.autoDisabledChannels,
      })
    } else if (summary.autoDisabledChannels > 0) {
      channelDot = 'bg-amber-500'
      channelTextClass = 'text-amber-600 dark:text-amber-400'
      channelHint = t('{{count}} auto-disabled', {
        count: summary.autoDisabledChannels,
      })
    } else {
      channelDot = 'bg-emerald-500'
      channelTextClass = 'text-emerald-600 dark:text-emerald-400'
      channelHint = t('All channels serving')
    }
  } else {
    channelTextClass = 'text-muted-foreground'
  }

  const tpsValue = summary.avgTps > 0 ? formatThroughput(summary.avgTps) : '—'
  const tpsDot =
    summary.avgTps > 0 ? 'bg-emerald-500' : 'bg-muted-foreground/45'
  let tpsHint = t('No performance data available')
  if (summary.totalModels > 0) {
    tpsHint = t('{{active}} / {{total}} models active', {
      active: summary.activeModels,
      total: summary.totalModels,
    })
  } else if (summary.avgTps > 0) {
    tpsHint = t('Real-time relay sampling')
  }

  return (
    <div className='grid grid-cols-1 gap-3 sm:grid-cols-2 xl:grid-cols-4'>
      <KpiCard
        dotClass={rateDot}
        label={t('Overall availability')}
        value={rateValue}
        valueClassName={rateTextClass}
        hint={rateHint}
        loading={props.loading}
      />
      <KpiCard
        dotClass={
          summary.avgLatencyMs > 0 ? 'bg-emerald-500' : 'bg-muted-foreground/45'
        }
        label={t('Average latency')}
        value={latencyValue}
        valueClassName={
          summary.avgLatencyMs > 0 ? 'text-foreground' : 'text-muted-foreground'
        }
        hint={latencyHint}
        loading={props.loading}
      />
      <KpiCard
        dotClass={channelDot}
        label={t('Serving channels')}
        value={channelValue}
        valueClassName={channelTextClass}
        hint={channelHint}
        loading={props.loading}
      />
      <KpiCard
        dotClass={tpsDot}
        label={t('Average throughput')}
        value={tpsValue}
        valueClassName={
          summary.avgTps > 0
            ? 'text-emerald-600 dark:text-emerald-400'
            : 'text-muted-foreground'
        }
        hint={tpsHint}
        loading={props.loading}
      />
    </div>
  )
}
