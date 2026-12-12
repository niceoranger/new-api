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
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { toIntlLocale } from '@/i18n/languages'
import { cn } from '@/lib/utils'

import { formatTopUpAmount } from '../lib'

interface PaymentMethodOptionProps {
  /** Display name of the payment method */
  name: string
  icon: ReactNode
  selected: boolean
  /**
   * Minimum top-up amount of this method. It is passed only while the chosen
   * amount is below it, which leaves the option unavailable.
   */
  minimum?: number
  /** Whether the minimum is an amount in CNY rather than whole units */
  minimumInCny?: boolean
  onSelect: () => void
}

/**
 * One selectable payment method. Choosing it only marks the method the confirm
 * button pays with.
 */
export function PaymentMethodOption(props: PaymentMethodOptionProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const disabled = props.minimum !== undefined
  const minimum = props.minimum
  const minimumLabel =
    minimum === undefined
      ? undefined
      : formatTopUpAmount(minimum, props.minimumInCny === true, locale)
  const disabledReason = disabled
    ? t('Minimum topup amount: {{amount}}', { amount: minimumLabel })
    : undefined
  const disabledLabel = disabled
    ? `${t('Minimum:')} ${minimumLabel}`
    : undefined

  const option = (
    <Button
      type='button'
      variant='outline'
      aria-pressed={props.selected}
      onClick={props.onSelect}
      disabled={disabled}
      title={disabledReason}
      aria-label={
        disabledReason ? `${props.name}. ${disabledReason}` : props.name
      }
      className={cn(
        'min-h-14 min-w-0 justify-start gap-2 rounded-lg px-3 py-2 text-left',
        props.selected &&
          'border-foreground bg-foreground/5 dark:border-foreground dark:bg-foreground/10'
      )}
    >
      {props.icon}
      <span className='flex min-w-0 flex-col items-start gap-0.5'>
        <span className='max-w-full truncate'>{props.name}</span>
        {disabledLabel && (
          <span className='text-muted-foreground max-w-full truncate text-[11px] leading-4 font-normal'>
            {disabledLabel}
          </span>
        )}
      </span>
    </Button>
  )

  if (!disabled) {
    return option
  }

  return (
    <TooltipProvider>
      <Tooltip>
        <TooltipTrigger render={option} />
        <TooltipContent>{disabledReason}</TooltipContent>
      </Tooltip>
    </TooltipProvider>
  )
}
