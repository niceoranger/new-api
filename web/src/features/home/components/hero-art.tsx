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
import {
  FileCode2,
  Globe,
  type LucideIcon,
  Puzzle,
  Terminal,
} from 'lucide-react'

import { getLobeIcon } from '@/lib/lobe-icon'
import { cn } from '@/lib/utils'

type HeroChip = {
  key: string
  label: string
  /** Lobe brand icon name, or a lucide icon for tool chips */
  brand?: string
  icon?: LucideIcon
  /** Percentage offsets inside the art box */
  className: string
  floatDelay: string
}

// Same arrangement as the reference hero: providers on the left, dev tools on
// the right; the lower right stays clear for the launch progress card
const HERO_CHIPS: HeroChip[] = [
  {
    key: 'chat',
    label: 'Chat Completions',
    brand: 'OpenAI',
    className: 'left-0 top-[0%]',
    floatDelay: '0s',
  },
  {
    key: 'claude',
    label: 'Claude Code',
    brand: 'Claude',
    className: 'left-0 top-[22%]',
    floatDelay: '1.2s',
  },
  {
    key: 'gemini',
    label: 'Gemini',
    brand: 'Gemini',
    className: 'left-0 top-[44%]',
    floatDelay: '2.4s',
  },
  {
    key: 'terminal',
    label: 'Terminal',
    icon: Terminal,
    className: 'left-[4%] top-[66%]',
    floatDelay: '3.6s',
  },
  {
    key: 'file',
    label: 'File Edit',
    icon: FileCode2,
    className: 'right-0 top-[4%]',
    floatDelay: '0.6s',
  },
  {
    key: 'browser',
    label: 'Browser',
    icon: Globe,
    className: 'right-0 top-[32%]',
    floatDelay: '1.8s',
  },
  {
    key: 'mcp',
    label: 'MCP Tools',
    icon: Puzzle,
    className: 'right-0 top-[58%]',
    floatDelay: '3s',
  },
]

interface HeroArtProps {
  logo: string
  className?: string
}

/**
 * Hero illustration built from the deployment's own brand: the site logo on a
 * lit stage, orbited by capability chips. Replaces the reference mascot while
 * keeping its composition (providers left, developer tools right).
 */
export function HeroArt(props: HeroArtProps) {
  return (
    <div
      className={cn(
        'relative mx-auto aspect-[5/4] w-full max-w-[560px]',
        props.className
      )}
      aria-hidden='true'
    >
      <div className='bg-primary/15 dark:bg-primary/25 pointer-events-none absolute top-1/2 left-1/2 h-[62%] w-[62%] -translate-x-1/2 -translate-y-1/2 rounded-full blur-3xl' />

      {/* Orbit rings behind the logo */}
      <svg
        className='pointer-events-none absolute inset-0 h-full w-full'
        viewBox='0 0 560 448'
        fill='none'
        preserveAspectRatio='xMidYMid meet'
      >
        <ellipse
          cx='280'
          cy='224'
          rx='236'
          ry='150'
          stroke='var(--border)'
          strokeWidth='1'
        />
        <ellipse
          cx='280'
          cy='224'
          rx='196'
          ry='118'
          transform='rotate(-10 280 224)'
          stroke='var(--border)'
          strokeWidth='0.9'
          strokeDasharray='5 7'
        />
      </svg>

      <div className='home-logo-stage absolute top-1/2 left-1/2 flex size-[30%] -translate-x-1/2 -translate-y-1/2 items-center justify-center rounded-[28%]'>
        <img
          src={props.logo}
          alt=''
          className='size-[62%] rounded-[22%] object-contain'
        />
      </div>

      {HERO_CHIPS.map((chip) => (
        <div
          key={chip.key}
          className={cn(
            'bg-card/90 text-foreground home-float absolute z-10 flex items-center gap-1.5 rounded-xl border px-2 py-1.5 text-[11px] font-medium whitespace-nowrap shadow-[0_6px_18px_-8px_rgba(36,117,232,0.35)] backdrop-blur-sm sm:gap-2 sm:px-3.5 sm:py-2 sm:text-[13px]',
            chip.className
          )}
          style={{ animationDelay: chip.floatDelay }}
        >
          <span className='text-foreground/80 flex size-4 shrink-0 items-center justify-center sm:size-[18px]'>
            {chip.brand
              ? getLobeIcon(chip.brand, 18)
              : chip.icon && <chip.icon className='size-4' strokeWidth={1.8} />}
          </span>
          <span>{chip.label}</span>
        </div>
      ))}
    </div>
  )
}
