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
import { Activity, RefreshCw, Search, X } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { IconBadge } from '@/components/ui/icon-badge'
import { Input } from '@/components/ui/input'
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select'
import { Separator } from '@/components/ui/separator'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { formatTimeStr } from '@/lib/format'
import { cn } from '@/lib/utils'

import { TIME_RANGE_OPTIONS } from '../lib/monitor'
import type {
  GroupOption,
  HealthFilter,
  OverallHealthState,
  SortOption,
  TimeRangeHours,
} from '../types'

type StatusHeaderCardProps = {
  overallState: OverallHealthState
  servingChannels: number
  totalChannels: number
  loading: boolean
  isFetching: boolean
  lastUpdatedAt: number
  onRefresh: () => void
  group: string
  groupOptions: readonly GroupOption[]
  onGroupChange: (group: string) => void
  vendor: string
  vendors: readonly string[]
  onVendorChange: (vendor: string) => void
  health: HealthFilter
  onHealthChange: (health: HealthFilter) => void
  sort: SortOption
  onSortChange: (sort: SortOption) => void
  search: string
  onSearchChange: (search: string) => void
  hours: TimeRangeHours
  onHoursChange: (hours: TimeRangeHours) => void
  hasActiveFilters: boolean
  onResetFilters: () => void
}

const HEALTH_OPTIONS: ReadonlyArray<{ value: HealthFilter; labelKey: string }> =
  [
    { value: 'all', labelKey: 'All' },
    { value: 'healthy', labelKey: 'Healthy' },
    { value: 'warning', labelKey: 'Degraded' },
    { value: 'critical', labelKey: 'Outage' },
    { value: 'unknown', labelKey: 'No data' },
  ]

const SORT_OPTIONS: ReadonlyArray<{ value: SortOption; labelKey: string }> = [
  { value: 'default', labelKey: 'Default' },
  { value: 'rate_desc', labelKey: 'Availability: high to low' },
  { value: 'rate_asc', labelKey: 'Availability: low to high' },
  { value: 'latency_asc', labelKey: 'Latency: low to high' },
  { value: 'latency_desc', labelKey: 'Latency: high to low' },
]

function getOverallBannerMeta(state: OverallHealthState): {
  dotClass: string
  labelKey: string
  tone: 'success' | 'warning' | 'destructive' | 'primary'
} {
  if (state === 'operational') {
    return {
      dotClass: 'bg-emerald-500',
      labelKey: 'All systems operational',
      tone: 'success',
    }
  }
  if (state === 'degraded') {
    return {
      dotClass: 'bg-amber-500',
      labelKey: 'Some channels or models are degraded',
      tone: 'warning',
    }
  }
  if (state === 'outage') {
    return {
      dotClass: 'bg-red-500',
      labelKey: 'Service disruption detected',
      tone: 'destructive',
    }
  }
  return {
    dotClass: 'bg-muted-foreground/50',
    labelKey: 'Waiting for monitoring data',
    tone: 'primary',
  }
}

export function StatusHeaderCard(props: StatusHeaderCardProps) {
  const { t } = useTranslation()
  const banner = getOverallBannerMeta(props.overallState)

  const groupItems = useMemo(
    () =>
      props.groupOptions.map((item) => ({
        value: item.value,
        label: item.label,
      })),
    [props.groupOptions]
  )

  const vendorItems = useMemo(
    () => [
      { value: 'all', label: t('All vendors') },
      ...props.vendors.map((name) => ({ value: name, label: name })),
    ],
    [props.vendors, t]
  )

  const sortItems = useMemo(
    () =>
      SORT_OPTIONS.map((item) => ({
        value: item.value,
        label: t(item.labelKey),
      })),
    [t]
  )

  const updatedLabel =
    props.lastUpdatedAt > 0
      ? formatTimeStr(new Date(props.lastUpdatedAt))
      : null

  return (
    <Card className='gap-0 py-0'>
      <div className='flex flex-wrap items-center justify-between gap-3 px-4 py-4 sm:px-5'>
        <div className='flex min-w-0 items-center gap-3'>
          <IconBadge tone={banner.tone} size='lg'>
            <Activity />
          </IconBadge>
          <div className='min-w-0'>
            <h2 className='text-foreground truncate text-base font-semibold tracking-tight'>
              {t('Service status overview')}
            </h2>
            <p className='text-muted-foreground mt-0.5 flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs'>
              <span className='inline-flex items-center gap-1.5'>
                <span
                  className={cn(
                    'size-2 shrink-0 rounded-full',
                    banner.dotClass,
                    props.overallState === 'operational' && 'animate-pulse'
                  )}
                  aria-hidden='true'
                />
                <span>{t(banner.labelKey)}</span>
              </span>
              {!props.loading && props.totalChannels > 0 && (
                <>
                  <span aria-hidden='true'>·</span>
                  <span className='tabular-nums'>
                    {t('{{serving}}/{{total}} channels serving', {
                      serving: props.servingChannels,
                      total: props.totalChannels,
                    })}
                  </span>
                </>
              )}
              <span aria-hidden='true'>·</span>
              <span>{t('Auto-refreshes every minute')}</span>
            </p>
          </div>
        </div>

        <div className='flex items-center gap-2'>
          {updatedLabel && (
            <span className='text-muted-foreground hidden text-xs tabular-nums sm:inline'>
              {t('Last updated')} {updatedLabel}
            </span>
          )}
          <Button
            type='button'
            variant='outline'
            size='icon-sm'
            aria-label={t('Refresh')}
            disabled={props.isFetching}
            onClick={props.onRefresh}
          >
            <RefreshCw
              className={cn('size-3.5', props.isFetching && 'animate-spin')}
              aria-hidden='true'
            />
          </Button>
        </div>
      </div>

      <Separator />

      <div
        role='region'
        aria-label={t('Filter channels and models')}
        className='flex flex-wrap items-center gap-2 px-4 py-3 sm:px-5'
      >
        <ToggleGroup
          aria-label={t('Health status')}
          spacing={0}
          className='bg-muted rounded-lg p-0.5'
          value={[props.health]}
          onValueChange={(next) => {
            const first = next[0]
            if (
              first === 'all' ||
              first === 'healthy' ||
              first === 'warning' ||
              first === 'critical' ||
              first === 'unknown'
            ) {
              props.onHealthChange(first)
            }
          }}
        >
          {HEALTH_OPTIONS.map((option) => (
            <ToggleGroupItem
              key={option.value}
              value={option.value}
              size='sm'
              className='text-muted-foreground aria-pressed:bg-background aria-pressed:text-foreground h-6.5 rounded-md! px-2 text-xs aria-pressed:shadow-xs'
            >
              {t(option.labelKey)}
            </ToggleGroupItem>
          ))}
        </ToggleGroup>

        <Separator orientation='vertical' className='hidden h-5 lg:block' />

        {props.groupOptions.length > 1 ? (
          <Select
            items={groupItems}
            value={props.group}
            onValueChange={(value) => {
              if (typeof value === 'string') props.onGroupChange(value)
            }}
          >
            <SelectTrigger
              size='sm'
              aria-label={t('Group')}
              className='min-w-28 text-xs'
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent alignItemWithTrigger={false} side='bottom'>
              <SelectGroup>
                {props.groupOptions.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    <span>{item.label}</span>
                    {item.description && item.description !== item.label && (
                      <span className='text-muted-foreground ml-1 truncate text-xs'>
                        {item.description}
                      </span>
                    )}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        ) : (
          <Badge variant='outline' className='h-7 rounded-md px-2 text-xs'>
            {t('Group')}: {props.group}
          </Badge>
        )}

        {props.vendors.length > 0 && (
          <Select
            items={vendorItems}
            value={props.vendor}
            onValueChange={(value) => {
              if (typeof value === 'string') props.onVendorChange(value)
            }}
          >
            <SelectTrigger
              size='sm'
              aria-label={t('Vendor')}
              className='min-w-28 text-xs'
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent alignItemWithTrigger={false} side='bottom'>
              <SelectGroup>
                {vendorItems.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectGroup>
            </SelectContent>
          </Select>
        )}

        <Select
          items={sortItems}
          value={props.sort}
          onValueChange={(value) => {
            if (
              value === 'default' ||
              value === 'rate_desc' ||
              value === 'rate_asc' ||
              value === 'latency_asc' ||
              value === 'latency_desc'
            ) {
              props.onSortChange(value)
            }
          }}
        >
          <SelectTrigger
            size='sm'
            aria-label={t('Sort by')}
            className='min-w-32 text-xs'
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent alignItemWithTrigger={false} side='bottom'>
            <SelectGroup>
              {sortItems.map((item) => (
                <SelectItem key={item.value} value={item.value}>
                  {item.label}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>

        <div className='relative w-full sm:w-48'>
          <Search
            className='text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2'
            aria-hidden='true'
          />
          <Input
            type='search'
            value={props.search}
            onChange={(event) => props.onSearchChange(event.target.value)}
            placeholder={t('Search channel or model...')}
            aria-label={t('Search channel or model...')}
            className='h-7 pl-8 text-xs md:text-xs'
          />
        </div>

        {props.hasActiveFilters && (
          <Button
            type='button'
            variant='ghost'
            size='xs'
            onClick={props.onResetFilters}
            className='text-muted-foreground h-7 px-2 text-xs'
          >
            <X className='size-3' aria-hidden='true' />
            {t('Clear filters')}
          </Button>
        )}

        <ToggleGroup
          aria-label={t('Time range')}
          spacing={0}
          className='bg-muted rounded-lg p-0.5 lg:ml-auto'
          value={[String(props.hours)]}
          onValueChange={(next) => {
            const first = next[0]
            if (first === '6') props.onHoursChange(6)
            else if (first === '24') props.onHoursChange(24)
            else if (first === '72') props.onHoursChange(72)
            else if (first === '168') props.onHoursChange(168)
          }}
        >
          {TIME_RANGE_OPTIONS.map((option) => (
            <ToggleGroupItem
              key={option.hours}
              value={String(option.hours)}
              size='sm'
              className='text-muted-foreground aria-pressed:bg-background aria-pressed:text-foreground h-6.5 rounded-md! px-2.5 text-xs tabular-nums aria-pressed:shadow-xs'
            >
              {t(option.shortLabelKey)}
            </ToggleGroupItem>
          ))}
        </ToggleGroup>
      </div>
    </Card>
  )
}
