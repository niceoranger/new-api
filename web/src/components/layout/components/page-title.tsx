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
import { createPortal } from 'react-dom'

import { useHeaderTitleSlot } from '@/context/header-title-provider'
import { cn } from '@/lib/utils'

type PageTitleProps = {
  title: ReactNode
  /** One line under the title. */
  description?: ReactNode
  className?: string
}

/**
 * Title of a console page. In the console it renders in the app header,
 * above the page; rendered anywhere else, it falls back to a heading that
 * opens the page.
 */
export function PageTitle(props: PageTitleProps) {
  const slot = useHeaderTitleSlot()

  if (props.title == null) return null

  const heading = (
    <div
      className={cn(
        'min-w-0 flex-1',
        slot && 'flex flex-col justify-center gap-0.5',
        !slot && props.className
      )}
    >
      <h2
        className={cn(
          'truncate font-semibold tracking-tight',
          slot ? 'text-lg leading-tight' : 'text-xl sm:text-2xl'
        )}
      >
        {props.title}
      </h2>
      {props.description != null && (
        <p
          className={cn(
            'text-muted-foreground truncate text-sm',
            slot ? 'max-sm:hidden' : 'mt-1'
          )}
        >
          {props.description}
        </p>
      )}
    </div>
  )

  if (slot) {
    return slot.container ? createPortal(heading, slot.container) : null
  }
  return heading
}
