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
import { Box, CircleDollarSign, Clock3, FileText, Info } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { QuotaDetailsPopover } from '@/components/quota-details-popover'
import type { ModelUsageSummary } from '@/features/dashboard/api'
import { MetricTile } from '@/features/dashboard/components/overview/metric-tile'
import {
  calculateDashboardStats,
  safeDivide,
} from '@/features/dashboard/lib/stats'
import type { QuotaDataItem } from '@/features/dashboard/types'
import { toIntlLocale } from '@/i18n/languages'
import {
  formatCompactNumber,
  formatLogQuota,
  formatNumber,
  formatTokenVolume,
} from '@/lib/format'
import { useSystemConfigStore } from '@/stores/system-config-store'

interface LogStatCardsProps {
  data: QuotaDataItem[]
  summary?: ModelUsageSummary
  minutes: number
  loading: boolean
  failed: boolean
}

function TokenBreakdown(props: { summary: ModelUsageSummary }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const summary = props.summary
  const counts = [
    { label: t('Input'), tokens: summary.input_tokens },
    { label: t('Output'), tokens: summary.output_tokens },
  ]
  const cache = `${t('Cache')}: ${formatTokenVolume(summary.cache_tokens, 2)}`
  const details = [
    ...counts,
    { label: t('Cache'), tokens: summary.cache_tokens },
    { label: t('Cache Read'), tokens: summary.cache_read_tokens },
    { label: t('Cache Write'), tokens: summary.cache_write_tokens },
  ]
  return (
    <div className='flex min-w-0 flex-wrap items-center gap-x-1.5 gap-y-0.5'>
      {counts.map((item) => (
        <span
          key={item.label}
          className='whitespace-nowrap'
          title={formatNumber(item.tokens, locale)}
        >
          {item.label}: {formatTokenVolume(item.tokens, 2)}
          <span aria-hidden className='hidden @min-[14rem]/tile:inline'>
            {' /'}
          </span>
        </span>
      ))}
      <QuotaDetailsPopover
        title={t('Token Breakdown')}
        triggerLabel={`${cache} · ${t('Token Breakdown')}`}
        className='w-auto'
        triggerClassName='gap-1 py-0 text-xs'
        details={details.map((item) => ({
          label: item.label,
          value: formatNumber(item.tokens, locale),
        }))}
        description={
          summary.cache_read_tokens + summary.cache_write_tokens >
          summary.cache_tokens
            ? t(
                'Overlapping cache reads and writes are counted only once in the total.'
              )
            : undefined
        }
      >
        <span>{cache}</span>
        <Info aria-hidden />
      </QuotaDetailsPopover>
    </div>
  )
}

export function LogStatCards(props: LogStatCardsProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  useSystemConfigStore((state) => state.config.currency)
  // The hourly chart can lag behind the log. Never mix its totals with live details.
  const summary = props.summary
  const fallback = useMemo(
    () => (summary ? undefined : calculateDashboardStats(props.data)),
    [summary, props.data]
  )
  const count = summary?.count ?? fallback?.totalCount ?? 0
  const tokens = summary
    ? summary.input_tokens + summary.output_tokens + summary.cache_tokens
    : (fallback?.totalTokens ?? 0)
  const quota = summary?.quota ?? fallback?.totalQuota ?? 0
  const cost = formatLogQuota(quota)
  const duration = summary?.average_use_time
  const standard = summary?.standard_quota
  const standardCost =
    standard != null && standard > quota ? formatLogQuota(standard) : null
  const status = {
    centered: true,
    loading: props.loading,
    failed: props.failed,
  }
  const ready = !props.loading && !props.failed
  const number = (value: number) => {
    const full = formatNumber(value, locale)
    return (
      <span title={full}>
        {full.length > 7 ? formatCompactNumber(value, locale) : full}
      </span>
    )
  }
  let costHint = null
  if (ready && count > 0) {
    costHint =
      standardCost && standardCost !== cost ? (
        <>
          {t('Standard')} <s>{standardCost}</s>
        </>
      ) : (
        <>
          {t('Per request')} {formatLogQuota(quota / count)}
        </>
      )
  }

  return (
    <div className='grid min-w-0 grid-cols-2 gap-3 @4xl:grid-cols-4'>
      <MetricTile
        {...status}
        icon={FileText}
        tone='blue'
        label={t('Total requests')}
        value={number(count)}
        hint={
          ready ? (
            <>
              {t('Average RPM')} {number(safeDivide(count, props.minutes))}
            </>
          ) : null
        }
      />
      <MetricTile
        {...status}
        icon={Box}
        tone='amber'
        label={t('Total tokens')}
        value={
          <span title={formatNumber(tokens, locale)}>
            {formatTokenVolume(tokens, 2)}
          </span>
        }
        hint={ready && summary ? <TokenBreakdown summary={summary} /> : null}
      />
      <MetricTile
        {...status}
        icon={CircleDollarSign}
        tone='emerald'
        label={t('Total spent')}
        value={
          <span className='text-emerald-700 dark:text-emerald-400' title={cost}>
            {cost}
          </span>
        }
        hint={costHint}
      />
      <MetricTile
        {...status}
        icon={Clock3}
        tone='violet'
        label={t('Average duration')}
        value={duration == null ? '—' : `${duration.toFixed(2)}s`}
      />
    </div>
  )
}
