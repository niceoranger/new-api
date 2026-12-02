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

interface SectionHeadingProps {
  /** Two-digit section number rendered before the label, e.g. "02" */
  index: string
  /** Short uppercase label rendered after the number, e.g. "WHY" */
  label: string
  title: ReactNode
  description?: ReactNode
  /** Right-aligned action on desktop, stacked on mobile */
  aside?: ReactNode
  className?: string
}

export function SectionHeading(props: SectionHeadingProps) {
  return (
    <div
      className={cn(
        'flex flex-col justify-between gap-4 md:flex-row md:items-end',
        props.className
      )}
    >
      <div className='max-w-3xl'>
        <p className='mb-2.5 flex items-center gap-2 font-mono text-[11px] font-medium tracking-[0.14em] uppercase select-none'>
          <span className='text-muted-foreground'>{props.index}</span>
          <span
            aria-hidden='true'
            className='bg-border h-3 w-px rounded-full'
          />
          <span className='text-foreground'>{props.label}</span>
        </p>
        <h2 className='text-foreground text-[27px] leading-tight font-bold tracking-[-0.02em] md:text-[33px]'>
          {props.title}
        </h2>
        {props.description && (
          <div className='text-muted-foreground mt-2.5 text-[14.5px] leading-relaxed'>
            {props.description}
          </div>
        )}
      </div>
      {props.aside && <div className='shrink-0 md:pb-1'>{props.aside}</div>}
    </div>
  )
}
