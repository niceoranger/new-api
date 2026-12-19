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
import { Activity, ChevronDown } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import {
  StaticDataTable,
  staticDataTableClassNames,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { EmptyState } from '@/components/empty-state'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import {
  formatLatency,
  formatThroughput,
  formatUptimePct,
  getSuccessRateTextClass,
} from '@/features/performance-metrics/lib/format'
import { toIntlLocale } from '@/i18n/languages'
import {
  formatNumber,
  formatTimestamp,
  formatTimestampRelative,
} from '@/lib/format'
import { cn } from '@/lib/utils'

import {
  CHANNEL_STATUS_AUTO_DISABLED,
  CHANNEL_STATUS_ENABLED,
  getHealthBadgeVariant,
  getHealthDotClass,
  isIssueHealth,
} from '../lib/monitor'
import type {
  ChannelMonitorRow,
  DetailQuickFilter,
  HealthState,
  ModelMonitorRow,
  MonitorSubject,
} from '../types'

const SKELETON_KEYS = ['d1', 'd2', 'd3', 'd4', 'd5'] as const

function getHealthLabelKey(health: HealthState): string {
  if (health === 'healthy') return 'Healthy'
  if (health === 'warning') return 'Degraded'
  if (health === 'critical') return 'Outage'
  return 'No data'
}

type StatusDetailCardProps = {
  subject: MonitorSubject
  onSubjectChange: (subject: MonitorSubject) => void
  quickFilter: DetailQuickFilter
  onQuickFilterChange: (filter: DetailQuickFilter) => void
  channelRows: readonly ChannelMonitorRow[]
  modelRows: readonly ModelMonitorRow[]
  group: string
  loading: boolean
  visibleLimit: number
  onShowMore: () => void
  hasActiveFilters: boolean
}

export function StatusDetailCard(props: StatusDetailCardProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  const filteredChannels = useMemo(
    () =>
      props.quickFilter === 'issues'
        ? props.channelRows.filter((row) => isIssueHealth(row.health))
        : [...props.channelRows],
    [props.channelRows, props.quickFilter]
  )

  const filteredModels = useMemo(
    () =>
      props.quickFilter === 'issues'
        ? props.modelRows.filter((row) => isIssueHealth(row.health))
        : [...props.modelRows],
    [props.modelRows, props.quickFilter]
  )

  const channelColumns = useMemo<StaticDataTableColumn<ChannelMonitorRow>[]>(
    () => [
      {
        id: 'channel',
        header: t('channelStatus.name'),
        className: 'w-[30%] min-w-[200px] pl-4 sm:pl-5',
        cellClassName: 'py-3 pl-4 sm:pl-5',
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
              <div
                data-table-text='secondary'
                className='text-muted-foreground truncate'
              >
                {row.modelCount > 0
                  ? t('{{count}} models', { count: row.modelCount })
                  : props.group}
              </div>
              <div className='text-foreground truncate font-medium'>
                {row.name}
              </div>
            </div>
          </div>
        ),
      },
      {
        id: 'status',
        header: t('Status'),
        className: 'w-[24%] min-w-[150px]',
        cellClassName: 'py-3',
        cell: (row) => {
          let variant: 'success' | 'warning' | 'neutral' = 'neutral'
          let label = t('channelStatus.disabled')
          if (row.status === CHANNEL_STATUS_ENABLED) {
            variant = 'success'
            label = t('channelStatus.enabled')
          } else if (row.status === CHANNEL_STATUS_AUTO_DISABLED) {
            variant = 'warning'
            label = t('channelStatus.autoDisabled')
          }
          return (
            <div className='space-y-0.5'>
              <StatusBadge
                copyable={false}
                showDot
                type='text'
                variant={variant}
                label={label}
              />
              <div
                data-table-text='secondary'
                className='text-muted-foreground tabular-nums'
              >
                {row.testTime > 0
                  ? formatTimestampRelative(row.testTime, 'seconds', locale)
                  : '—'}
              </div>
            </div>
          )
        },
      },
      {
        id: 'latency',
        header: t('channelStatus.latency'),
        className: 'w-[26%] min-w-[160px]',
        cellClassName: 'py-3 font-mono tabular-nums',
        cell: (row) => {
          let secondary = '—'
          if (row.avgLatencyMs > 0 && row.probeLatencyMs > 0) {
            secondary = t('Probe {{latency}}', {
              latency: formatLatency(row.probeLatencyMs),
            })
          } else if (row.testTime > 0) {
            secondary = formatTimestamp(row.testTime)
          }
          return (
            <div className='space-y-0.5'>
              <div className='text-foreground'>
                {row.latencyMs > 0 ? formatLatency(row.latencyMs) : '—'}
              </div>
              <div
                data-table-text='secondary'
                className='text-muted-foreground'
              >
                {secondary}
              </div>
            </div>
          )
        },
      },
      {
        id: 'availability',
        header: t('Availability'),
        className: 'w-[20%] min-w-[120px] pr-4 text-right sm:pr-5',
        cellClassName: 'py-3 pr-4 text-right font-mono tabular-nums sm:pr-5',
        cell: (row) => (
          <div className='space-y-0.5'>
            <div
              className={
                row.successRate === null
                  ? 'text-muted-foreground'
                  : getSuccessRateTextClass(row.successRate)
              }
            >
              {row.successRate === null
                ? '—'
                : formatUptimePct(row.successRate)}
            </div>
            {row.requests > 0 && (
              <div
                data-table-text='secondary'
                className='text-muted-foreground'
              >
                {t('{{count}} requests', {
                  count: formatNumber(row.requests, locale),
                })}
              </div>
            )}
          </div>
        ),
      },
    ],
    [locale, props.group, t]
  )

  const modelColumns = useMemo<StaticDataTableColumn<ModelMonitorRow>[]>(
    () => [
      {
        id: 'model',
        header: t('Model'),
        className: 'w-[34%] min-w-[210px] pl-4 sm:pl-5',
        cellClassName: 'py-3 pl-4 sm:pl-5',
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
              {row.vendorName && (
                <div
                  data-table-text='secondary'
                  className='text-muted-foreground truncate'
                >
                  {row.vendorName}
                </div>
              )}
              <div className='text-foreground truncate font-mono!'>
                {row.modelName}
              </div>
            </div>
          </div>
        ),
      },
      {
        id: 'status',
        header: t('Status'),
        className: 'w-[22%] min-w-[140px]',
        cellClassName: 'py-3',
        cell: (row) => (
          <div className='space-y-0.5'>
            <StatusBadge
              copyable={false}
              showDot
              type='text'
              variant={getHealthBadgeVariant(row.health)}
              label={t(getHealthLabelKey(row.health))}
            />
            <div
              data-table-text='secondary'
              className='text-muted-foreground tabular-nums'
            >
              {t('{{active}}/{{total}} active slots', {
                active: row.activeSlots,
                total: row.slots.length,
              })}
            </div>
          </div>
        ),
      },
      {
        id: 'latency',
        header: t('Latency / Speed'),
        className: 'w-[24%] min-w-[150px]',
        cellClassName: 'py-3 font-mono tabular-nums',
        cell: (row) => (
          <div className='space-y-0.5'>
            <div className='text-foreground'>
              {row.avgLatencyMs > 0 ? formatLatency(row.avgLatencyMs) : '—'}
            </div>
            <div data-table-text='secondary' className='text-muted-foreground'>
              {row.avgTps > 0 ? formatThroughput(row.avgTps) : '—'}
            </div>
          </div>
        ),
      },
      {
        id: 'availability',
        header: t('Availability'),
        className: 'w-[20%] min-w-[120px] pr-4 text-right sm:pr-5',
        cellClassName: 'py-3 pr-4 text-right font-mono tabular-nums sm:pr-5',
        cell: (row) => (
          <span
            className={
              row.successRate === null
                ? 'text-muted-foreground'
                : getSuccessRateTextClass(row.successRate)
            }
          >
            {row.successRate === null ? '—' : formatUptimePct(row.successRate)}
          </span>
        ),
      },
    ],
    [t]
  )

  const totalCount =
    props.subject === 'models' ? filteredModels.length : filteredChannels.length
  const visibleModels = filteredModels.slice(0, props.visibleLimit)
  const visibleChannels = filteredChannels.slice(0, props.visibleLimit)
  const remaining = Math.max(0, totalCount - props.visibleLimit)

  let emptyDescription =
    props.subject === 'models'
      ? t('No models available in this group.')
      : t('channelStatus.empty')
  if (props.quickFilter === 'issues') {
    emptyDescription = t('No issues detected in this window.')
  } else if (props.hasActiveFilters) {
    emptyDescription = t('No channels or models match the current filters.')
  }

  let body
  if (props.loading) {
    body = (
      <div className='space-y-3 px-4 py-4 sm:px-5'>
        {SKELETON_KEYS.map((key) => (
          <div key={key} className='flex items-center justify-between gap-4'>
            <Skeleton className='h-9 w-48' />
            <Skeleton className='h-9 w-28' />
            <Skeleton className='h-9 w-28' />
            <Skeleton className='h-6 w-16' />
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
      <StaticDataTable
        columns={modelColumns}
        data={visibleModels}
        getRowKey={(row) => row.id}
        className={staticDataTableClassNames.embeddedContainer}
        tableClassName='min-w-[660px]'
        headerRowClassName={staticDataTableClassNames.mutedHeaderRow}
        getRowClassName={() => 'hover:bg-muted/30'}
      />
    )
  } else {
    body = (
      <StaticDataTable
        columns={channelColumns}
        data={visibleChannels}
        getRowKey={(row) => row.id}
        className={staticDataTableClassNames.embeddedContainer}
        tableClassName='min-w-[660px]'
        headerRowClassName={staticDataTableClassNames.mutedHeaderRow}
        getRowClassName={() => 'hover:bg-muted/30'}
      />
    )
  }

  return (
    <Card className='gap-0 py-0'>
      <div className='flex flex-wrap items-center justify-between gap-3 border-b px-4 py-3.5 sm:px-5'>
        <div className='flex items-center gap-3'>
          <Tabs
            value={props.subject}
            onValueChange={(value) => {
              if (value === 'models' || value === 'channels') {
                props.onSubjectChange(value)
              }
            }}
          >
            <TabsList aria-label={t('Detail view')}>
              <TabsTrigger value='models' className='px-3 text-xs'>
                {t('Models')} ({formatNumber(props.modelRows.length, locale)})
              </TabsTrigger>
              <TabsTrigger value='channels' className='px-3 text-xs'>
                {t('Channels')} (
                {formatNumber(props.channelRows.length, locale)})
              </TabsTrigger>
            </TabsList>
          </Tabs>
          <span className='text-muted-foreground hidden text-xs sm:inline'>
            {t('Status details')}
          </span>
        </div>

        <div className='flex flex-col items-end gap-1'>
          <ToggleGroup
            aria-label={t('Detail filter')}
            spacing={0}
            className='bg-muted rounded-lg p-0.5'
            value={[props.quickFilter]}
            onValueChange={(next) => {
              const first = next[0]
              if (first === 'all' || first === 'issues') {
                props.onQuickFilterChange(first)
              }
            }}
          >
            <ToggleGroupItem
              value='all'
              size='sm'
              className='text-muted-foreground aria-pressed:bg-background aria-pressed:text-foreground h-6.5 rounded-md! px-2.5 text-xs aria-pressed:shadow-xs'
            >
              {t('All')}
            </ToggleGroupItem>
            <ToggleGroupItem
              value='issues'
              size='sm'
              className='text-muted-foreground aria-pressed:bg-background aria-pressed:text-foreground h-6.5 rounded-md! px-2.5 text-xs aria-pressed:shadow-xs'
            >
              {t('Issues only')}
            </ToggleGroupItem>
          </ToggleGroup>
          {!props.loading && (
            <span className='text-muted-foreground text-[11px] tabular-nums'>
              {t('{{count}} items', { count: totalCount })}
            </span>
          )}
        </div>
      </div>

      {body}

      {!props.loading && remaining > 0 && (
        <div className='border-t px-4 py-2 text-center'>
          <Button
            type='button'
            variant='ghost'
            size='sm'
            onClick={props.onShowMore}
            className='text-muted-foreground text-xs'
          >
            <ChevronDown className='size-3.5' aria-hidden='true' />
            {t('Show more ({{count}} remaining)', { count: remaining })}
          </Button>
        </div>
      )}
    </Card>
  )
}
