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
import type { ReactNode } from 'react'

import { cn } from '@/lib/utils'

export interface ModelCardPriceProps {
  /** Name of the price, e.g. "Input". */
  label?: ReactNode
  /** What one unit is, shown after the label, e.g. "Per million tokens". */
  unitDescription?: string
  /** Formatted price; model cards list the cheapest route first. */
  price: string
  /** Muted text right after the price, e.g. "/M" or "/ request". */
  suffix?: string
  /** Muted comparison lines under the price, e.g. ">272K · $2.4". */
  notes?: string[]
  className?: string
}

/** One price of a model card: the current price stands out, the rest is muted. */
export function ModelCardPrice(props: ModelCardPriceProps) {
  return (
    <div
      className={cn(
        'grid min-w-0 grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-1.5 gap-y-1',
        props.className
      )}
    >
      {props.label && (
        <span className='text-xs font-medium whitespace-nowrap'>
          {props.label}
        </span>
      )}
      {/* The price suffix already names the unit, so the description is
          dropped when the column is too narrow to show it. */}
      {props.unitDescription && (
        <span className='@container min-w-0'>
          <span
            className='text-muted-foreground hidden truncate text-xs @min-[4.5rem]:block'
            title={props.unitDescription}
          >
            {props.unitDescription}
          </span>
        </span>
      )}
      <span className='col-span-2 flex flex-wrap items-baseline gap-x-1 font-mono text-lg font-semibold tabular-nums'>
        <span>{props.price}</span>
        {props.suffix && (
          <span className='text-muted-foreground text-xs font-normal whitespace-nowrap'>
            {props.suffix}
          </span>
        )}
      </span>
      {props.notes?.map((note) => (
        <span
          key={note}
          className='text-muted-foreground col-span-2 font-mono text-xs tabular-nums'
        >
          {note}
        </span>
      ))}
    </div>
  )
}
