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
import dayjs from 'dayjs'
import { CalendarDays } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import {
  TIME_GRANULARITY_OPTIONS,
  TIME_RANGE_PRESETS,
} from '@/features/dashboard/constants'
import {
  detectQuickRangeDays,
  granularityForRangeDays,
} from '@/features/dashboard/lib/filters'
import type { DashboardFilters } from '@/features/dashboard/types'
import { getRollingDateRange } from '@/lib/time'

interface UsageRangeBarProps {
  filters: DashboardFilters
  start: number
  end: number
  onFilterChange: (filters: DashboardFilters) => void
}

const optionClass =
  'h-7 px-2.5 text-xs text-muted-foreground aria-pressed:bg-background aria-pressed:text-foreground aria-pressed:shadow-xs'

export function UsageRangeBar(props: UsageRangeBarProps) {
  const { t } = useTranslation()
  const days = detectQuickRangeDays(props.filters)
  const format =
    dayjs.unix(props.start).year() === dayjs.unix(props.end).year()
      ? 'MM-DD HH:mm'
      : 'YYYY-MM-DD HH:mm'
  return (
    <div className='bg-card flex flex-wrap items-center justify-between gap-x-4 gap-y-2 rounded-xl border px-3 py-3 shadow-xs sm:px-4'>
      <div className='flex flex-wrap items-center gap-2'>
        <span className='flex items-center gap-2 text-sm font-medium'>
          <CalendarDays aria-hidden className='text-muted-foreground size-4' />
          {t('Time range')}
        </span>
        <ToggleGroup
          aria-label={t('Time range')}
          value={days ? [String(days)] : []}
          spacing={1}
          className='bg-muted flex-wrap p-0.5'
          onValueChange={([value]) => {
            if (!value) return
            const rangeDays = Number(value)
            const { start, end } = getRollingDateRange(rangeDays)
            props.onFilterChange({
              ...props.filters,
              start_timestamp: start,
              end_timestamp: end,
              time_granularity: granularityForRangeDays(rangeDays),
            })
          }}
        >
          {TIME_RANGE_PRESETS.map((range) => (
            <ToggleGroupItem
              className={optionClass}
              key={range.days}
              value={String(range.days)}
            >
              {range.days === 1 ? t('Last 24 hours') : t(range.label)}
            </ToggleGroupItem>
          ))}
        </ToggleGroup>
        <span className='text-muted-foreground text-xs tabular-nums'>
          {dayjs.unix(props.start).format(format)} –{' '}
          {dayjs.unix(props.end).format(format)}
        </span>
        {props.filters.username && (
          <span
            className='bg-muted max-w-48 truncate rounded-md px-2 py-1 text-xs'
            title={props.filters.username}
          >
            {props.filters.username}
          </span>
        )}
      </div>
      <div className='flex items-center gap-2'>
        <span className='text-muted-foreground text-xs'>
          {t('Time Granularity')}
        </span>
        <ToggleGroup
          aria-label={t('Time Granularity')}
          spacing={1}
          className='bg-muted p-0.5'
          value={[props.filters.time_granularity ?? 'hour']}
          onValueChange={([value]) => {
            if (value === 'hour' || value === 'day' || value === 'week') {
              props.onFilterChange({
                ...props.filters,
                time_granularity: value,
              })
            }
          }}
        >
          {TIME_GRANULARITY_OPTIONS.map((option) => (
            <ToggleGroupItem
              className={optionClass}
              key={option.value}
              value={option.value}
            >
              {option.value === 'week' ? t('Weekly') : t(option.label)}
            </ToggleGroupItem>
          ))}
        </ToggleGroup>
      </div>
    </div>
  )
}
