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
import { useCallback, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { Skeleton } from '@/components/ui/skeleton'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import {
  buildUsageAxisLabels,
  type UsageBucket,
  type UsageSeriesPoint,
  type UsageTotals,
} from '@/features/dashboard/lib/usage-series'
import { toIntlLocale } from '@/i18n/languages'
import { formatCompactNumber, formatNumber, formatQuota } from '@/lib/format'
import { useThemeColor } from '@/lib/theme-color'
import { useChartTheme } from '@/lib/use-chart-theme'
import { VCHART_OPTION } from '@/lib/vchart'

type TrendMetric = 'spend' | 'requests' | 'tokens'
type TrendField = 'quota' | 'count' | 'tokens'

const METRIC_FIELD: Record<TrendMetric, TrendField> = {
  spend: 'quota',
  requests: 'count',
  tokens: 'tokens',
}

const METRICS: readonly { value: TrendMetric; labelKey: string }[] = [
  { value: 'spend', labelKey: 'Spending' },
  { value: 'requests', labelKey: 'Requests' },
  { value: 'tokens', labelKey: 'Tokens' },
]

interface UsageTrendChartProps {
  series: UsageSeriesPoint[]
  bucket: UsageBucket
  totals: UsageTotals
  loading?: boolean
}

/**
 * Spend / requests / tokens for the selected period. The three column heads
 * double as tabs for the trend line below them; a quiet period shows an
 * empty message over a bare axis.
 */
export function UsageTrendChart(props: UsageTrendChartProps) {
  const { t, i18n } = useTranslation()
  const { resolvedTheme, themeReady } = useChartTheme()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [metric, setMetric] = useState<TrendMetric>('spend')

  const isDark = resolvedTheme === 'dark'
  // A canvas chart cannot read CSS variables. The theme ink is resolved to an
  // `rgba(r, g, b, a)` (or `rgb(r, g, b)`) string, and its channels are re-mixed
  // at the alphas the axis and the area need, so the chart follows the active
  // theme preset. The fallback respects dark/light mode before hydration.
  const ink = useThemeColor('--foreground')
  const inkRgb =
    ink?.match(/^rgba?\((\d+,\s*\d+,\s*\d+)/)?.[1] ??
    (isDark ? '236, 235, 231' : '31, 30, 28')
  const lineColor = `rgba(${inkRgb}, 1)`
  const axisTextColor = `rgba(${inkRgb}, 0.45)`
  const areaTopColor = `rgba(${inkRgb}, ${isDark ? 0.14 : 0.1})`

  const values = useMemo(() => {
    const labels = buildUsageAxisLabels(props.series, props.bucket)
    return props.series.map((point, index) => ({
      label: labels[index],
      value: point[METRIC_FIELD[metric]],
    }))
  }, [metric, props.bucket, props.series])
  const hasData = values.some((item) => item.value > 0)

  const metricValues: Record<TrendMetric, string> = {
    spend: formatQuota(props.totals.quota),
    requests: formatNumber(props.totals.count, locale),
    tokens: formatNumber(props.totals.tokens, locale),
  }
  const metricHints: Record<TrendMetric, string> = {
    spend: `${t('Requests')} ${formatNumber(props.totals.count, locale)}`,
    requests: `${t('Tokens')} ${formatNumber(props.totals.tokens, locale)}`,
    tokens: `${t('Cache Read')} ${formatNumber(
      props.totals.cacheReadTokens,
      locale
    )} · ${t('Cache Creation')} ${formatNumber(
      props.totals.cacheCreationTokens,
      locale
    )}`,
  }

  const metricLabel = t(
    METRICS.find((item) => item.value === metric)?.labelKey ?? 'Spending'
  )
  const formatAxisValue = useCallback(
    (raw: number | string) =>
      metric === 'spend'
        ? formatQuota(Number(raw))
        : formatCompactNumber(Number(raw), locale),
    [locale, metric]
  )

  const spec = useMemo(
    () => ({
      type: 'area' as const,
      data: [{ id: 'usage', values }],
      xField: 'label',
      yField: 'value',
      padding: { top: 12, right: 8, bottom: 4, left: 8 },
      legends: { visible: false },
      line: { visible: hasData, style: { stroke: lineColor, lineWidth: 1.5 } },
      point: { visible: false },
      area: {
        visible: hasData,
        style: {
          fill: {
            gradient: 'linear',
            x0: 0,
            y0: 0,
            x1: 0,
            y1: 1,
            stops: [
              { offset: 0, color: areaTopColor },
              { offset: 1, color: 'rgba(0, 0, 0, 0)' },
            ],
          },
        },
      },
      axes: [
        {
          orient: 'bottom',
          label: {
            style: { fill: axisTextColor, fontSize: 10 },
            autoHide: true,
            autoLimit: true,
          },
          tick: { visible: false },
          domainLine: { visible: false },
        },
        {
          orient: 'left',
          visible: hasData,
          nice: true,
          zero: true,
          label: {
            formatMethod: (raw: number | string) => formatAxisValue(raw),
            style: { fill: axisTextColor, fontSize: 10 },
          },
          grid: { visible: false },
          tick: { visible: false },
          domainLine: { visible: false },
        },
      ],
      tooltip: {
        dimension: {
          title: {
            value: (datum: Record<string, unknown>) =>
              String(datum?.label ?? ''),
          },
          content: [
            {
              key: metricLabel,
              value: (datum: Record<string, unknown>) =>
                formatAxisValue(Number(datum?.value) || 0),
            },
          ],
        },
      },
      animationAppear: { duration: 400 },
      theme: isDark ? 'dark' : 'light',
      background: 'transparent',
    }),
    [
      areaTopColor,
      axisTextColor,
      formatAxisValue,
      hasData,
      isDark,
      lineColor,
      metricLabel,
      values,
    ]
  )
  const chartKey = [
    metric,
    props.bucket,
    resolvedTheme,
    lineColor,
    hasData,
    values.map((item) => item.value).join(','),
  ].join('|')

  return (
    <div className='min-w-0'>
      <Tabs
        value={metric}
        onValueChange={(value) => setMetric(value as TrendMetric)}
      >
        <TabsList
          variant='line'
          className='border-border w-full gap-0 rounded-none border-b p-0 group-data-horizontal/tabs:h-auto'
        >
          {METRICS.map((item) => (
            <TabsTrigger
              key={item.value}
              value={item.value}
              className='border-border data-active:border-foreground text-foreground h-auto min-w-0 flex-col items-start gap-1.5 rounded-none border-x-0 border-t-2 border-b-0 px-2 py-3 text-left whitespace-normal after:hidden data-active:bg-transparent sm:px-5'
            >
              <span className='text-muted-foreground text-xs'>
                {t(item.labelKey)}
              </span>
              {props.loading ? (
                <Skeleton className='h-10 w-full' />
              ) : (
                <>
                  <span className='max-w-full text-base font-medium wrap-anywhere tabular-nums sm:text-lg'>
                    {metricValues[item.value]}
                  </span>
                  <span className='text-muted-foreground w-full text-[11px] wrap-anywhere'>
                    {metricHints[item.value]}
                  </span>
                </>
              )}
            </TabsTrigger>
          ))}
        </TabsList>
      </Tabs>

      <div className='relative h-56 sm:h-60'>
        {props.loading ? (
          <Skeleton className='size-full rounded-none' />
        ) : (
          <>
            {themeReady && (
              <VChart key={chartKey} spec={spec} option={VCHART_OPTION} />
            )}
            {!hasData && (
              <p className='text-muted-foreground pointer-events-none absolute inset-0 flex items-center justify-center pb-6 text-sm'>
                {t('No usage in this period')}
              </p>
            )}
          </>
        )}
      </div>
    </div>
  )
}
