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
import type { LucideIcon } from 'lucide-react'
import type { ReactNode } from 'react'

import { Card } from '@/components/ui/card'
import { IconBadge } from '@/components/ui/icon-badge'
import { Skeleton } from '@/components/ui/skeleton'
import { cn } from '@/lib/utils'

const iconColors = {
  teal: 'bg-teal-500/10 text-teal-700 dark:text-teal-300',
  blue: 'bg-blue-500/10 text-blue-700 dark:text-blue-300',
  emerald: 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-300',
  violet: 'bg-violet-500/10 text-violet-700 dark:text-violet-300',
  amber: 'bg-amber-500/10 text-amber-700 dark:text-amber-300',
  rose: 'bg-rose-500/10 text-rose-700 dark:text-rose-300',
}

export interface MetricTileProps {
  icon: LucideIcon
  tone: keyof typeof iconColors
  label: string
  value: ReactNode
  hint?: ReactNode
  loading?: boolean
  failed?: boolean
  centered?: boolean
  className?: string
}

export function MetricTile(props: MetricTileProps) {
  const Icon = props.icon
  let value = props.value
  if (props.loading) value = <Skeleton className='h-7 w-20 max-w-full' />
  else if (props.failed) value = '—'

  return (
    <Card
      role='group'
      aria-label={props.label}
      aria-busy={props.loading}
      data-card-hover='false'
      className={cn(
        '@container/tile min-w-0 py-0',
        props.centered ? 'border ring-0' : 'justify-center',
        props.className
      )}
    >
      <div
        className={cn(
          'grid grid-cols-[auto_minmax(0,1fr)] items-center gap-x-2 gap-y-1 p-3 @min-[12rem]/tile:gap-x-3',
          props.centered
            ? '@min-[12rem]/tile:gap-y-1.5 @min-[12rem]/tile:px-4 @min-[12rem]/tile:py-5 @min-[14rem]/tile:grow @min-[14rem]/tile:content-center'
            : '@min-[10rem]/tile:items-start @min-[12rem]/tile:p-4'
        )}
      >
        <IconBadge
          className={cn(
            'size-7 @min-[12rem]/tile:size-9 @min-[12rem]/tile:[&>svg]:size-4.5',
            !props.centered && '@min-[10rem]/tile:row-span-3',
            props.centered &&
              (props.hint != null
                ? '@min-[14rem]/tile:row-span-3'
                : '@min-[14rem]/tile:row-span-2'),
            iconColors[props.tone]
          )}
        >
          <Icon />
        </IconBadge>
        <span
          className={cn(
            'text-muted-foreground text-xs wrap-anywhere',
            props.centered ? '@min-[12rem]/tile:text-[13px]' : 'font-medium'
          )}
        >
          {props.label}
        </span>
        <div
          className={cn(
            'col-span-full text-xl tracking-tight wrap-anywhere tabular-nums @min-[12rem]/tile:text-2xl',
            props.centered
              ? 'font-bold @min-[14rem]/tile:col-span-1'
              : 'font-semibold @min-[10rem]/tile:col-span-1'
          )}
        >
          {value}
        </div>
        {props.hint != null && (
          <div
            className={cn(
              'text-muted-foreground col-span-full flex flex-wrap items-center gap-x-1.5 text-xs wrap-anywhere tabular-nums',
              props.centered
                ? '@min-[14rem]/tile:col-span-1'
                : '@min-[10rem]/tile:col-span-1'
            )}
          >
            {props.hint}
          </div>
        )}
      </div>
    </Card>
  )
}
