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
import { Activity, BarChart3, ChevronDown, ChevronUp } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import {
  StaticDataTable,
  staticDataTableClassNames,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { IconBadge } from '@/components/ui/icon-badge'
import { Skeleton } from '@/components/ui/skeleton'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { TooltipProvider } from '@/components/ui/tooltip'
import {
  formatLatency,
  formatThroughput,
  formatUptimePct,
  getSuccessRateTextClass,
} from '@/features/performance-metrics/lib/format'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import {
  CHANNEL_STATUS_AUTO_DISABLED,
  CHANNEL_STATUS_ENABLED,
  getHealthDotClass,
  getTimeRangeSpec,
} from '../lib/monitor'
import type {
  ChannelMonitorRow,
  ModelMonitorRow,
  MonitorSubject,
  TimeRangeHours,
} from '../types'
import { HeatmapRowBar } from './HeatmapRowBar'

const DEFAULT_HEATMAP_LIMIT = 20
const SKELETON_KEYS = ['s1', 's2', 's3', 's4', 's5', 's6'] as const

type AvailabilityHeatmapCardProps = {
  subject: MonitorSubject
  onSubjectChange: (subject: MonitorSubject) => void
  channelRows: readonly ChannelMonitorRow[]
  modelRows: readonly ModelMonitorRow[]
  hours: TimeRangeHours
  group: string
  loading: boolean
  expanded: boolean
  onToggleExpanded: () => void
  hasActiveFilters: boolean
}

export function AvailabilityHeatmapCard(props: AvailabilityHeatmapCardProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const spec = getTimeRangeSpec(props.hours)
  const intervalKey =
    props.subject === 'models' ? spec.modelIntervalKey : spec.channelIntervalKey

  const timelineHeader = useMemo(
    () => (
      <div className='flex items-center justify-between gap-2 normal-case'>
        <span>{t(spec.startLabelKey)}</span>
        <span className='inline-flex items-center gap-1'>
          <span
            className='size-1.5 rounded-full bg-emerald-500'
            aria-hidden='true'
          />
          {t('Now')}
        </span>
      </div>
    ),
    [spec.startLabelKey, t]
  )

  const hasRequestVolume = props.channelRows.some((row) => row.requests > 0)

  const channelColumns = useMemo<StaticDataTableColumn<ChannelMonitorRow>[]>(
    () => [
      {
        id: 'name',
        header: t('channelStatus.name'),
        className: 'w-[220px] min-w-[180px] pl-4 sm:pl-5',
        cellClassName: 'py-2.5 pl-4 sm:pl-5',
        cell: (row) => {
          let statusLabel = t('channelStatus.disabled')
          if (row.status === CHANNEL_STATUS_ENABLED) {
            statusLabel = t('channelStatus.enabled')
          } else if (row.status === CHANNEL_STATUS_AUTO_DISABLED) {
            statusLabel = t('channelStatus.autoDisabled')
          }
          const subtitle =
            row.modelCount > 0
              ? `${statusLabel} · ${t('{{count}} models', { count: row.modelCount })}`
              : `${statusLabel} · ${props.group}`
          return (
            <div className='flex min-w-0 items-center gap-2.5'>
              <span
                className={cn(
                  'size-2 shrink-0 rounded-full',
                  getHealthDotClass(row.health)
                )}
                aria-hidden='true'
              />
              <div className='min-w-0'>
                <div className='text-foreground truncate font-medium'>
                  {row.name}
                </div>
                <div
                  data-table-text='secondary'
                  className='text-muted-foreground truncate'
                >
                  {subtitle}
                </div>
              </div>
            </div>
          )
        },
      },
      {
        id: 'availability',
        header: t('Availability'),
        className: 'w-[100px] text-right',
        cellClassName: 'w-[100px] py-2.5 text-right font-mono tabular-nums',
        cell: (row) =>
          row.successRate === null ? (
            <span className='text-muted-foreground'>—</span>
          ) : (
            <span className={getSuccessRateTextClass(row.successRate)}>
              {formatUptimePct(row.successRate)}
            </span>
          ),
      },
      {
        id: 'latency',
        header: t('Latency'),
        className: 'w-[92px] text-right',
        cellClassName:
          'text-muted-foreground w-[92px] py-2.5 text-right font-mono tabular-nums',
        cell: (row) => (row.latencyMs > 0 ? formatLatency(row.latencyMs) : '—'),
      },
      {
        id: 'volume',
        header: hasRequestVolume ? t('Requests') : t('Models'),
        className: 'w-[96px] text-right',
        cellClassName:
          'text-muted-foreground w-[96px] py-2.5 text-right font-mono tabular-nums',
        cell: (row) => {
          if (hasRequestVolume) {
            return row.requests > 0 ? formatNumber(row.requests, locale) : '—'
          }
          return row.modelCount > 0 ? formatNumber(row.modelCount, locale) : '—'
        },
      },
      {
        id: 'timeline',
        header: timelineHeader,
        className: 'min-w-[300px] pr-4 sm:pr-5',
        cellClassName: 'min-w-[300px] py-2.5 pr-4 sm:pr-5',
        cell: (row) => (
          <HeatmapRowBar
            rowLabel={row.name}
            slots={row.slots}
            hours={props.hours}
          />
        ),
      },
    ],
    [hasRequestVolume, locale, props.group, props.hours, t, timelineHeader]
  )

  const modelColumns = useMemo<StaticDataTableColumn<ModelMonitorRow>[]>(
    () => [
      {
        id: 'name',
        header: t('Model'),
        className: 'w-[240px] min-w-[190px] pl-4 sm:pl-5',
        cellClassName: 'py-2.5 pl-4 sm:pl-5',
        cell: (row) => (
          <div className='flex min-w-0 items-center gap-2.5'>
            <span
              className={cn(
                'size-2 shrink-0 rounded-full',
                getHealthDotClass(row.health)
              )}
              aria-hidden='true'
            />
            <div className='min-w-0'>
              <div className='text-foreground truncate font-mono!'>
                {row.modelName}
              </div>
              {row.vendorName && (
                <div
                  data-table-text='secondary'
                  className='text-muted-foreground truncate'
                >
                  {row.vendorName}
                </div>
              )}
            </div>
          </div>
        ),
      },
      {
        id: 'availability',
        header: t('Availability'),
        className: 'w-[100px] text-right',
        cellClassName: 'w-[100px] py-2.5 text-right font-mono tabular-nums',
        cell: (row) =>
          row.successRate === null ? (
            <span className='text-muted-foreground'>—</span>
          ) : (
            <span className={getSuccessRateTextClass(row.successRate)}>
              {formatUptimePct(row.successRate)}
            </span>
          ),
      },
      {
        id: 'latency',
        header: t('Latency'),
        className: 'w-[92px] text-right',
        cellClassName:
          'text-muted-foreground w-[92px] py-2.5 text-right font-mono tabular-nums',
        cell: (row) =>
          row.avgLatencyMs > 0 ? formatLatency(row.avgLatencyMs) : '—',
      },
      {
        id: 'tps',
        header: t('Throughput'),
        className: 'w-[104px] text-right',
        cellClassName:
          'text-muted-foreground w-[104px] py-2.5 text-right font-mono tabular-nums',
        cell: (row) => (row.avgTps > 0 ? formatThroughput(row.avgTps) : '—'),
      },
      {
        id: 'timeline',
        header: timelineHeader,
        className: 'min-w-[300px] pr-4 sm:pr-5',
        cellClassName: 'min-w-[300px] py-2.5 pr-4 sm:pr-5',
        cell: (row) => (
          <HeatmapRowBar
            rowLabel={row.modelName}
            slots={row.slots}
            hours={props.hours}
          />
        ),
      },
    ],
    [props.hours, t, timelineHeader]
  )

  const totalCount =
    props.subject === 'models'
      ? props.modelRows.length
      : props.channelRows.length
  const visibleModels = props.expanded
    ? [...props.modelRows]
    : props.modelRows.slice(0, DEFAULT_HEATMAP_LIMIT)
  const visibleChannels = props.expanded
    ? [...props.channelRows]
    : props.channelRows.slice(0, DEFAULT_HEATMAP_LIMIT)

  let emptyDescription =
    props.subject === 'models'
      ? t('No models available in this group.')
      : t('channelStatus.empty')
  if (props.hasActiveFilters) {
    emptyDescription = t('No channels or models match the current filters.')
  }

  let body
  if (props.loading) {
    body = (
      <div className='space-y-3 px-4 py-4 sm:px-5'>
        {SKELETON_KEYS.map((key) => (
          <div key={key} className='flex items-center gap-4'>
            <Skeleton className='h-8 w-44 shrink-0' />
            <Skeleton className='h-5 w-16 shrink-0' />
            <Skeleton className='h-5 w-14 shrink-0' />
            <Skeleton className='h-4 flex-1' />
          </div>
        ))}
      </div>
    )
  } else if (totalCount === 0) {
    body = (
      <EmptyState
        icon={Activity}
        className='min-h-48'
        title={t('No matching results')}
        description={emptyDescription}
      />
    )
  } else if (props.subject === 'models') {
    body = (
      <TooltipProvider delay={80}>
        <StaticDataTable
          columns={modelColumns}
          data={visibleModels}
          getRowKey={(row) => row.id}
          className={staticDataTableClassNames.embeddedContainer}
          tableClassName='min-w-[820px]'
          headerRowClassName={staticDataTableClassNames.mutedHeaderRow}
          getRowClassName={() => 'hover:bg-muted/30'}
        />
      </TooltipProvider>
    )
  } else {
    body = (
      <TooltipProvider delay={80}>
        <StaticDataTable
          columns={channelColumns}
          data={visibleChannels}
          getRowKey={(row) => row.id}
          className={staticDataTableClassNames.embeddedContainer}
          tableClassName='min-w-[800px]'
          headerRowClassName={staticDataTableClassNames.mutedHeaderRow}
          getRowClassName={() => 'hover:bg-muted/30'}
        />
      </TooltipProvider>
    )
  }

  return (
    <Card className='gap-0 py-0'>
      <div className='flex flex-wrap items-center justify-between gap-3 border-b px-4 py-3.5 sm:px-5'>
        <div className='flex min-w-0 items-center gap-2.5'>
          <IconBadge tone='success' size='sm'>
            <BarChart3 />
          </IconBadge>
          <div className='min-w-0'>
            <h3 className='text-foreground truncate text-sm font-semibold'>
              {t('Availability heatmap')}
            </h3>
            <p className='text-muted-foreground truncate text-xs'>
              {t('Hover or focus a block to inspect bucket details')} ·{' '}
              {t('{{interval}} per block', { interval: t(intervalKey) })}
            </p>
          </div>
        </div>

        <div className='flex flex-wrap items-center gap-2'>
          <Badge variant='outline' className='h-7 rounded-md px-2 text-xs'>
            {t(spec.windowLabelKey)}
          </Badge>
          <Tabs
            value={props.subject}
            onValueChange={(value) => {
              if (value === 'models' || value === 'channels') {
                props.onSubjectChange(value)
              }
            }}
          >
            <TabsList aria-label={t('Heatmap view')}>
              <TabsTrigger value='models' className='px-2.5 text-xs'>
                {t('Models')} ({formatNumber(props.modelRows.length, locale)})
              </TabsTrigger>
              <TabsTrigger value='channels' className='px-2.5 text-xs'>
                {t('Channels')} (
                {formatNumber(props.channelRows.length, locale)})
              </TabsTrigger>
            </TabsList>
          </Tabs>
        </div>
      </div>

      {body}

      {!props.loading && totalCount > DEFAULT_HEATMAP_LIMIT && (
        <div className='border-t px-4 py-2 text-center'>
          <Button
            type='button'
            variant='ghost'
            size='sm'
            onClick={props.onToggleExpanded}
            className='text-muted-foreground text-xs'
          >
            {props.expanded ? (
              <>
                <ChevronUp className='size-3.5' aria-hidden='true' />
                {t('Show less')}
              </>
            ) : (
              <>
                <ChevronDown className='size-3.5' aria-hidden='true' />
                {t('Show all ({{count}})', { count: totalCount })}
              </>
            )}
          </Button>
        </div>
      )}

      <div className='bg-muted/25 space-y-2.5 border-t px-4 py-3 sm:px-5'>
        <div className='flex items-center gap-2.5'>
          <span className='text-muted-foreground font-mono text-[11px] tabular-nums'>
            0%
          </span>
          <div
            className='h-2 flex-1 rounded-full bg-linear-to-r from-red-500 via-amber-400 to-emerald-500'
            aria-hidden='true'
          />
          <span className='text-muted-foreground font-mono text-[11px] tabular-nums'>
            100%
          </span>
        </div>
        <div className='text-muted-foreground flex flex-wrap items-center gap-x-4 gap-y-1 text-xs'>
          <span className='inline-flex items-center gap-1.5'>
            <span
              className='size-2 rounded-full bg-emerald-500'
              aria-hidden='true'
            />
            {t('Healthy (≥ 90%)')}
          </span>
          <span className='inline-flex items-center gap-1.5'>
            <span
              className='size-2 rounded-full bg-amber-500'
              aria-hidden='true'
            />
            {t('Degraded (70%–90%)')}
          </span>
          <span className='inline-flex items-center gap-1.5'>
            <span
              className='size-2 rounded-full bg-red-500'
              aria-hidden='true'
            />
            {t('Outage (< 70%)')}
          </span>
          <span className='inline-flex items-center gap-1.5'>
            <span
              className='bg-muted-foreground/30 size-2 rounded-full'
              aria-hidden='true'
            />
            {t('No data')}
          </span>
        </div>
      </div>
    </Card>
  )
}
