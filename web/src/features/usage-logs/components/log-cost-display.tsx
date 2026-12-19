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
  CrownIcon,
  Wallet01Icon,
  Wrench01Icon,
} from '@hugeicons/core-free-icons'
import { HugeiconsIcon } from '@hugeicons/react'
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import { Badge } from '@/components/ui/badge'
import {
  Tooltip,
  TooltipContent,
  TooltipProvider,
  TooltipTrigger,
} from '@/components/ui/tooltip'
import { formatLogQuota } from '@/lib/format'

import { hasToolSurcharge } from '../lib/format'
import type { LogOtherData } from '../types'

interface LogCostDisplayProps {
  quota: number
  other: LogOtherData | null
  showBillingSource?: boolean
  plain?: boolean
}

function ToolSurchargeMarker() {
  const { t } = useTranslation()
  const label = t('Includes tool-call surcharge')

  return (
    <Tooltip>
      <TooltipTrigger
        render={
          <Badge
            variant='warning'
            className='h-5 min-w-5 cursor-help gap-0 rounded-full px-1'
            role='img'
            aria-label={label}
            tabIndex={0}
            data-tool-surcharge-indicator='true'
          >
            <HugeiconsIcon
              icon={Wrench01Icon}
              strokeWidth={2}
              aria-hidden='true'
            />
            <span
              className='text-[9px] leading-none font-bold'
              aria-hidden='true'
            >
              +
            </span>
          </Badge>
        }
      />
      <TooltipContent>{label}</TooltipContent>
    </Tooltip>
  )
}

export function LogCostDisplay(props: LogCostDisplayProps) {
  const { t } = useTranslation()
  const isSubscription = props.other?.billing_source === 'subscription'
  const showToolSurcharge = hasToolSurcharge(props.other)
  const subscription = isSubscription
    ? props.other?.subscription_consumed
    : undefined
  const wallet = props.other?.wallet_quota_deducted ?? 0
  const hasWalletOverflow =
    subscription != null &&
    Number.isSafeInteger(subscription) &&
    Number.isSafeInteger(wallet) &&
    wallet > 0
  // When the subscription share is missing, quota already covers the whole log.
  const quota = hasWalletOverflow
    ? subscription + wallet
    : (subscription ?? props.quota)
  let source: string | undefined

  // Subscription logs keep their funding sources even after the plan expires.
  // Only the marker for wallet-only logs follows showBillingSource.
  if (hasWalletOverflow) {
    source = `${t('Subscription')} ${formatLogQuota(subscription)} + ${t('Wallet')} ${formatLogQuota(wallet)}`
  } else if (isSubscription) {
    source = t('Subscription')
  } else if (
    props.showBillingSource &&
    props.other?.billing_source === 'wallet'
  ) {
    source = t('Wallet')
  }

  return (
    <TooltipProvider>
      <div className='inline-flex w-fit items-center gap-1.5'>
        <StatusBadge
          type={props.plain ? 'text' : 'badge'}
          variant='neutral'
          size='lg'
          copyable={false}
          className={
            props.plain
              ? 'font-semibold text-emerald-700 tabular-nums dark:text-emerald-400'
              : 'border-border/80 bg-muted/60 text-foreground rounded-md border font-semibold tabular-nums'
          }
        >
          {source ? (
            <Tooltip>
              <TooltipTrigger
                render={
                  <span
                    className='inline-flex shrink-0 cursor-help items-center gap-0.5'
                    role='img'
                    aria-label={source}
                    tabIndex={0}
                  >
                    <HugeiconsIcon
                      icon={isSubscription ? CrownIcon : Wallet01Icon}
                      className='size-3.5'
                      strokeWidth={2}
                      aria-hidden='true'
                    />
                    {hasWalletOverflow && (
                      <HugeiconsIcon
                        icon={Wallet01Icon}
                        className='size-3.5'
                        strokeWidth={2}
                        aria-hidden='true'
                      />
                    )}
                  </span>
                }
              />
              <TooltipContent>{source}</TooltipContent>
            </Tooltip>
          ) : null}
          <span className='whitespace-nowrap'>{formatLogQuota(quota)}</span>
        </StatusBadge>
        {showToolSurcharge ? <ToolSurchargeMarker /> : null}
      </div>
    </TooltipProvider>
  )
}
