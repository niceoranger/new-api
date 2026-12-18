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
import { VChart } from '@visactor/react-vchart'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { useTheme } from '@/context/theme-provider'
import { PanelWrapper } from '@/features/dashboard/components/ui/panel-wrapper'
import { getDashboardChartColors } from '@/features/dashboard/lib/charts'
import {
  usageShares,
  type BreakdownDimension,
  type BreakdownMetric,
} from '@/features/dashboard/lib/usage-breakdown'
import type { FlowQuotaDataItem } from '@/features/dashboard/types'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuotaWithCurrency } from '@/lib/currency'
import { formatCompactNumber, formatNumber } from '@/lib/format'
import { VCHART_OPTION } from '@/lib/vchart'
import { useSystemConfigStore } from '@/stores/system-config-store'

interface UsageDistributionProps {
  dimension: BreakdownDimension
  rows: FlowQuotaDataItem[]
  loading: boolean
}

const colors = getDashboardChartColors(8)

export function UsageDistribution(props: UsageDistributionProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const { resolvedTheme } = useTheme()
  useSystemConfigStore((state) => state.config.currency)
  const [metric, setMetric] = useState<BreakdownMetric>('tokens')
  const [title, column] = {
    model: [t('Model distribution'), t('Model')],
    group: [t('Group distribution'), t('Group')],
    token: [t('API key distribution'), t('API Key')],
    channel: [t('Channel distribution'), t('Channel')],
  }[props.dimension]
  const shares = useMemo(
    () => usageShares(props.rows, props.dimension, metric, t('Other')),
    [props.rows, props.dimension, metric, t]
  )
  const slices = shares.filter((item) => item[metric] > 0)
  const compactValue = (value: number) => (
    <span title={formatNumber(value, locale)}>
      {value >= 10000
        ? formatCompactNumber(value, locale)
        : formatNumber(value, locale)}
    </span>
  )
  return (
    <PanelWrapper
      title={title}
      loading={props.loading}
      empty={!shares.length}
      emptyMessage={t('No usage in this period')}
      height='h-52'
      className='@container min-w-0 rounded-xl'
      contentClassName='p-3 sm:p-4'
      headerActions={
        <ToggleGroup
          size='sm'
          aria-label={title}
          spacing={1}
          className='bg-muted shrink-0 p-0.5'
          value={[metric]}
          onValueChange={([value]) => {
            if (value === 'tokens' || value === 'quota') setMetric(value)
          }}
        >
          <ToggleGroupItem
            className='aria-pressed:bg-background h-6 text-xs aria-pressed:shadow-xs'
            value='tokens'
          >
            {t('By tokens')}
          </ToggleGroupItem>
          <ToggleGroupItem
            className='aria-pressed:bg-background h-6 text-xs aria-pressed:shadow-xs'
            value='quota'
          >
            {t('By cost')}
          </ToggleGroupItem>
        </ToggleGroup>
      }
    >
      <div className='flex min-h-52 flex-col items-center justify-center gap-3 @lg:flex-row'>
        {slices.length > 0 && (
          <div
            aria-hidden
            className='size-36 shrink-0 @lg:size-40 @2xl:size-48'
          >
            <VChart
              option={VCHART_OPTION}
              spec={{
                type: 'pie',
                theme: resolvedTheme,
                background: 'transparent',
                padding: 0,
                data: [
                  {
                    id: 'shares',
                    values: slices.map((item) => ({
                      id: item.id,
                      value: item[metric],
                    })),
                  },
                ],
                outerRadius: 0.94,
                innerRadius: 0.58,
                padAngle: slices.length > 1 ? 1 : 0,
                valueField: 'value',
                categoryField: 'id',
                color: colors,
                legends: { visible: false },
                label: { visible: false },
                tooltip: {
                  mark: {
                    title: { visible: false },
                    content: [
                      {
                        key: (datum: Record<string, unknown>) =>
                          slices.find((item) => item.id === datum?.id)?.name ||
                          t('Unknown'),
                        value: (datum: Record<string, unknown>) =>
                          metric === 'quota'
                            ? formatQuotaWithCurrency(Number(datum?.value), {
                                digitsSmall: 6,
                                digitsLarge: 4,
                              })
                            : formatNumber(Number(datum?.value), locale),
                      },
                    ],
                  },
                },
              }}
            />
          </div>
        )}
        <StaticDataTable
          data={shares}
          getRowKey={(row) => row.id}
          tableProps={{ 'aria-label': title }}
          className='max-h-60 w-full min-w-0 overflow-auto rounded-none border-0 @lg:flex-1'
          tableClassName='text-xs tabular-nums [&_tbody>tr]:h-10! [&_td]:px-1.5 [&_th]:px-1.5'
          columns={[
            {
              id: 'name',
              header: column,
              cell: (row, index) => (
                <div className='flex items-center gap-1.5'>
                  <span
                    className='size-2 shrink-0 rounded-full'
                    style={{
                      backgroundColor:
                        row[metric] > 0 ? colors[index] : 'var(--muted)',
                    }}
                  />
                  <span
                    className='max-w-32 truncate @2xl:max-w-48'
                    title={row.name}
                  >
                    {row.name || t('Unknown')}
                  </span>
                </div>
              ),
            },
            {
              id: 'count',
              header: t('Requests'),
              className: 'text-right',
              cellClassName: 'text-right',
              cell: (row) => compactValue(row.count),
            },
            {
              id: 'tokens',
              header: t('Tokens'),
              className: 'text-right',
              cellClassName: 'text-right',
              cell: (row) => compactValue(row.tokens),
            },
            {
              id: 'quota',
              header: t('Cost'),
              className: 'text-right',
              cellClassName: 'text-right',
              cell: (row) => (
                <span className='text-emerald-700 dark:text-emerald-400'>
                  {formatQuotaWithCurrency(row.quota, {
                    digitsLarge: 4,
                    digitsSmall: 6,
                  })}
                </span>
              ),
            },
          ]}
        />
      </div>
    </PanelWrapper>
  )
}
