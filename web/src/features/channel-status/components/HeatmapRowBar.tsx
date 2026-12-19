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
import { memo } from 'react'
import { useTranslation } from 'react-i18next'

import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import {
  formatLatency,
  formatUptimePct,
  getSuccessRateDotClass,
} from '@/features/performance-metrics/lib/format'
import { toIntlLocale } from '@/i18n/languages'
import dayjs from '@/lib/dayjs'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import type { HeatmapSlot, TimeRangeHours } from '../types'

function formatSlotRange(
  startTs: number,
  endTs: number,
  hours: TimeRangeHours
): string {
  const start = dayjs(startTs * 1000)
  const end = dayjs(endTs * 1000)
  if (hours <= 24 && start.isSame(end, 'day')) {
    return `${start.format('MM-DD HH:mm')} – ${end.format('HH:mm')}`
  }
  return `${start.format('MM-DD HH:mm')} – ${end.format('MM-DD HH:mm')}`
}

type HeatmapRowBarProps = {
  rowLabel: string
  slots: readonly HeatmapSlot[]
  hours: TimeRangeHours
}

export const HeatmapRowBar = memo(function HeatmapRowBar(
  props: HeatmapRowBarProps
) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  return (
    <div
      className='flex w-full items-center gap-[3px]'
      role='group'
      aria-label={`${props.rowLabel} ${t('Availability heatmap')}`}
    >
      {props.slots.map((slot) => {
        const rangeText = formatSlotRange(slot.startTs, slot.endTs, props.hours)
        const rateText =
          slot.hasData && slot.successRate !== null
            ? formatUptimePct(slot.successRate)
            : t('No data')
        const cellColor =
          slot.hasData && slot.successRate !== null
            ? getSuccessRateDotClass(slot.successRate)
            : 'bg-muted-foreground/20 dark:bg-muted-foreground/25'

        return (
          <Tooltip key={slot.startTs}>
            <TooltipTrigger
              render={
                <button
                  type='button'
                  aria-label={`${props.rowLabel} ${rangeText}: ${rateText}`}
                  className={cn(
                    'focus-visible:ring-ring h-4 min-w-[5px] flex-1 cursor-default rounded-[3px] transition-opacity hover:opacity-80 focus-visible:ring-2 focus-visible:outline-none',
                    cellColor
                  )}
                />
              }
            />
            <TooltipContent side='top' className='font-mono text-xs'>
              <div className='space-y-0.5 text-left tabular-nums'>
                <div className='font-medium'>{rangeText}</div>
                <div>
                  {t('Availability')}: {rateText}
                </div>
                {slot.avgLatencyMs !== null && slot.avgLatencyMs > 0 && (
                  <div>
                    {t('Latency')}: {formatLatency(slot.avgLatencyMs)}
                  </div>
                )}
                {slot.requests > 0 && (
                  <div>
                    {t('{{successes}}/{{requests}} succeeded', {
                      successes: formatNumber(slot.successes, locale),
                      requests: formatNumber(slot.requests, locale),
                    })}
                  </div>
                )}
              </div>
            </TooltipContent>
          </Tooltip>
        )
      })}
    </div>
  )
})
