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
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { useTheme } from '@/context/theme-provider'
import { PanelWrapper } from '@/features/dashboard/components/ui/panel-wrapper'
import { tokenTrend } from '@/features/dashboard/lib/usage-breakdown'
import type { QuotaDataItem } from '@/features/dashboard/types'
import { toIntlLocale } from '@/i18n/languages'
import { formatCompactNumber, formatNumber } from '@/lib/format'
import { formatChartTime, type TimeGranularity } from '@/lib/time'
import { VCHART_OPTION } from '@/lib/vchart'

interface TokenTrendProps {
  rows: QuotaDataItem[]
  granularity: TimeGranularity
  loading: boolean
}

export function TokenTrend(props: TokenTrendProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const { resolvedTheme } = useTheme()
  const values = useMemo(
    () =>
      tokenTrend(props.rows, props.granularity).flatMap((point) => {
        const time = formatChartTime(point.timestamp, props.granularity)
        return [
          { time, series: t('Total Tokens'), value: point.tokens },
          { time, series: t('Cache Read'), value: point.read },
          { time, series: t('Cache Write'), value: point.write },
        ]
      }),
    [props.rows, props.granularity, t]
  )
  return (
    <PanelWrapper
      title={t('Token usage trend')}
      loading={props.loading}
      empty={!values.length}
      emptyMessage={t('No usage in this period')}
      height='h-52'
      className='min-w-0 rounded-xl'
      contentClassName='p-3 sm:p-4'
    >
      <div className='h-56'>
        <VChart
          option={VCHART_OPTION}
          spec={{
            type: 'area',
            theme: resolvedTheme,
            background: 'transparent',
            padding: 5,
            data: [{ id: 'tokens', values }],
            xField: 'time',
            yField: 'value',
            seriesField: 'series',
            stack: false,
            color: ['#4285f4', '#0bbbae', '#e6a23c'],
            area: { style: { fillOpacity: 0.09 } },
            point: { visible: values.length <= 90, style: { size: 5 } },
            legends: { visible: true, orient: 'top' },
            axes: [
              {
                orient: 'left',
                label: {
                  formatMethod: (value: string | number) =>
                    formatCompactNumber(Number(value), locale),
                },
              },
              {
                orient: 'bottom',
                label: { autoHide: true, autoRotate: false },
              },
            ],
            tooltip: {
              dimension: {
                content: [
                  {
                    key: (datum: Record<string, unknown>) =>
                      String(datum?.series),
                    value: (datum: Record<string, unknown>) =>
                      formatNumber(Number(datum?.value), locale),
                  },
                ],
              },
            },
          }}
        />
      </div>
    </PanelWrapper>
  )
}
