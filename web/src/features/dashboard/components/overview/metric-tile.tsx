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
        '@container/tile min-w-0 justify-center py-0',
        props.className
      )}
    >
      <div className='grid grid-cols-[auto_minmax(0,1fr)] items-center gap-x-2 gap-y-1 p-3 @min-[10rem]/tile:items-start @min-[12rem]/tile:gap-x-3 @min-[12rem]/tile:p-4'>
        <IconBadge
          className={cn(
            'size-7 @min-[10rem]/tile:row-span-3 @min-[12rem]/tile:size-9 @min-[12rem]/tile:[&>svg]:size-4.5',
            iconColors[props.tone]
          )}
        >
          <Icon />
        </IconBadge>
        <span className='text-muted-foreground text-xs font-medium wrap-anywhere'>
          {props.label}
        </span>
        <div className='col-span-full text-xl font-semibold tracking-tight wrap-anywhere tabular-nums @min-[10rem]/tile:col-span-1 @min-[12rem]/tile:text-2xl'>
          {value}
        </div>
        {props.hint != null && (
          <div className='text-muted-foreground col-span-full flex flex-wrap items-center gap-x-1.5 text-xs wrap-anywhere tabular-nums @min-[10rem]/tile:col-span-1'>
            {props.hint}
          </div>
        )}
      </div>
    </Card>
  )
}
