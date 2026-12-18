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
import { Box, Coins, Database, FileText } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { MetricTile } from '@/features/dashboard/components/overview/metric-tile'
import {
  calculateDashboardStats,
  safeDivide,
} from '@/features/dashboard/lib/stats'
import type { QuotaDataItem } from '@/features/dashboard/types'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatCompactNumber, formatNumber } from '@/lib/format'
import { useSystemConfigStore } from '@/stores/system-config-store'

interface LogStatCardsProps {
  data: QuotaDataItem[]
  minutes: number
  loading: boolean
  failed: boolean
}

export function LogStatCards(props: LogStatCardsProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  useSystemConfigStore((state) => state.config.currency)
  const stats = useMemo(() => calculateDashboardStats(props.data), [props.data])
  const status = { loading: props.loading, failed: props.failed }
  const number = (value: number) => {
    const full = formatNumber(value, locale)
    return (
      <span title={full}>
        {full.length > 7 ? formatCompactNumber(value, locale) : full}
      </span>
    )
  }
  const cost = formatQuotaWithCurrency(stats.totalQuota, {
    digitsLarge: 4,
    digitsSmall: 6,
  })
  const average =
    stats.totalCount > 0
      ? formatQuotaWithCurrency(stats.totalQuota / stats.totalCount, {
          digitsLarge: 4,
          digitsSmall: 6,
        })
      : '—'

  return (
    <div className='grid min-w-0 grid-cols-2 gap-3 @4xl:grid-cols-4'>
      <MetricTile
        {...status}
        icon={FileText}
        tone='blue'
        label={t('Total requests')}
        value={number(stats.totalCount)}
        hint={
          !props.loading &&
          !props.failed && (
            <>
              {t('Average RPM')}{' '}
              {number(safeDivide(stats.totalCount, props.minutes))}
            </>
          )
        }
      />
      <MetricTile
        {...status}
        icon={Box}
        tone='amber'
        label={t('Total Tokens')}
        value={number(stats.totalTokens)}
        hint={
          !props.loading &&
          !props.failed && (
            <>
              {t('Average TPM')}{' '}
              {number(safeDivide(stats.totalTokens, props.minutes))}
            </>
          )
        }
      />
      <MetricTile
        {...status}
        icon={Coins}
        tone='emerald'
        label={t('Total Cost')}
        value={
          <span className='text-emerald-700 dark:text-emerald-400' title={cost}>
            {cost}
          </span>
        }
        hint={
          !props.loading &&
          !props.failed && (
            <>
              {t('Per request')} {average}
            </>
          )
        }
      />
      <MetricTile
        {...status}
        icon={Database}
        tone='violet'
        label={t('Cache Read')}
        value={number(stats.totalCacheReadTokens)}
        hint={
          !props.loading &&
          !props.failed && (
            <>
              {t('Cache Write')} {number(stats.totalCacheCreationTokens)}
            </>
          )
        }
      />
    </div>
  )
}
