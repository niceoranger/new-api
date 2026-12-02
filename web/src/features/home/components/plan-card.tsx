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
import { Link } from '@tanstack/react-router'
import {
  ArrowRight,
  Crown,
  Gem,
  type LucideIcon,
  Rocket,
  Send,
  Sparkles,
  Star,
  User,
  Zap,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { formatCurrencyFromUSD } from '@/lib/currency'
import { cn } from '@/lib/utils'

import {
  EXAMPLE_LIST_PRICE,
  formatGroupRatio,
  type HomePlan,
} from '../lib/pricing-plans'

// Icons cycle through the cards in API order; the first one is the default group
const PLAN_ICONS: LucideIcon[] = [
  Crown,
  Gem,
  User,
  Send,
  Rocket,
  Sparkles,
  Zap,
  Star,
]

interface PlanCardProps {
  plan: HomePlan
  index: number
  locale: Intl.LocalesArgument
}

export function PlanCard(props: PlanCardProps) {
  const { t } = useTranslation()
  const plan = props.plan
  const Icon = PLAN_ICONS[props.index % PLAN_ICONS.length]
  const listPrice = formatCurrencyFromUSD(EXAMPLE_LIST_PRICE, {
    locale: props.locale,
  })
  const exampleCost = formatCurrencyFromUSD(plan.exampleCost, {
    locale: props.locale,
  })

  return (
    <article
      data-testid='home-plan-card'
      data-featured={plan.recommended ? 'true' : 'false'}
      className={cn(
        'bg-card relative flex min-w-0 flex-col rounded-lg border p-5 pt-6',
        plan.recommended && 'home-plan-featured'
      )}
    >
      {plan.recommended && (
        <span className='home-plan-badge'>{t('home.pricing.recommended')}</span>
      )}

      <div className='mb-3 flex h-8 items-center'>
        <span
          className={cn(
            'flex size-8 items-center justify-center rounded-lg',
            plan.recommended
              ? 'bg-primary text-primary-foreground'
              : 'bg-primary/10 text-primary'
          )}
        >
          <Icon className='size-4' strokeWidth={2} aria-hidden='true' />
        </span>
      </div>

      <h3
        className='text-foreground truncate text-[17px] font-bold'
        title={plan.name}
      >
        {plan.name}
      </h3>

      <p className='text-primary mt-4 text-[32px] leading-none font-bold tabular-nums'>
        {formatGroupRatio(plan.ratio)}
      </p>
      <p className='text-muted-foreground mt-1.5 text-[11.5px]'>
        {t('home.pricing.unit')}
      </p>

      <p className='text-muted-foreground mt-2 min-h-[40px] flex-1 text-[13px] leading-relaxed'>
        {plan.description || t('home.pricing.noDescription')}
      </p>

      <div className='mt-4 flex items-center justify-between border-t pt-3'>
        <span className='text-muted-foreground text-xs'>
          {t('home.pricing.officialUsage', { price: listPrice })}
        </span>
        <span className='text-primary text-[20px] font-bold tabular-nums'>
          ≈ {exampleCost}
        </span>
      </div>

      <Button
        variant={plan.recommended ? 'default' : 'outline'}
        className='group mt-3 w-full rounded-md'
        render={<Link to='/wallet' />}
      >
        {t('home.pricing.cta')}
        <ArrowRight
          className='transition-transform duration-200 group-hover:translate-x-0.5'
          aria-hidden='true'
        />
      </Button>
    </article>
  )
}
