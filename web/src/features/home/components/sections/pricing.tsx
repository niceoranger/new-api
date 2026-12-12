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
import { ArrowRight, Building2, Coins } from 'lucide-react'
import { type CSSProperties, useMemo, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { AnimateInView } from '@/components/animate-in-view'
import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { usePricingData } from '@/features/pricing/hooks'
import { useSystemConfig } from '@/hooks/use-system-config'
import { toIntlLocale } from '@/i18n/languages'
import { formatCurrencyFromUSD } from '@/lib/currency'
import { formatPercent } from '@/lib/format'

import { HOME_CONTAINER } from '../../constants'
import {
  buildHomePlans,
  EXAMPLE_LIST_PRICE,
  getRecommendedPlan,
} from '../../lib/pricing-plans'
import { PlanCard } from '../plan-card'
import { SectionHeading } from '../section-heading'

export function Pricing() {
  const { t, i18n } = useTranslation()
  const { systemName } = useSystemConfig()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const { usableGroup, groupRatio, isLoading, error, refetch } =
    usePricingData()

  const plans = useMemo(
    () => buildHomePlans(usableGroup, groupRatio),
    [usableGroup, groupRatio]
  )
  const recommended = getRecommendedPlan(plans)
  // The saving only makes sense when the best group is cheaper than list price
  const showComparison = recommended !== null && recommended.ratio < 1
  const listPrice = formatCurrencyFromUSD(EXAMPLE_LIST_PRICE, { locale })

  let plansContent: ReactNode
  if (isLoading) {
    plansContent = (
      <div className='border-border/40 flex min-h-[260px] items-center justify-center rounded-lg border'>
        <LoadingState />
      </div>
    )
  } else if (error) {
    const httpStatus = (error as { response?: { status?: number } })?.response
      ?.status
    const requiresLogin = httpStatus === 401 || httpStatus === 403
    plansContent = requiresLogin ? (
      <div className='bg-card border-border/60 flex flex-col items-center justify-center gap-3 rounded-lg border px-6 py-10 text-center'>
        <p className='text-muted-foreground text-sm'>
          {t('home.pricing.loginRequired')}
        </p>
        <Button
          variant='default'
          size='sm'
          render={<Link to='/sign-in' search={{ redirect: '/pricing' }} />}
        >
          {t('Sign in')}
          <ArrowRight className='size-4' aria-hidden='true' />
        </Button>
      </div>
    ) : (
      <ErrorState
        className='border-border/40 rounded-lg border'
        description={t('home.pricing.error')}
        onRetry={() => refetch()}
      />
    )
  } else if (plans.length === 0) {
    plansContent = (
      <EmptyState
        className='border-border/40 rounded-lg border'
        description={t('home.pricing.empty')}
      />
    )
  } else {
    plansContent = (
      <div
        className='home-plans grid gap-3'
        style={
          {
            '--plan-cols-sm': Math.min(plans.length, 2),
            '--plan-cols-lg': Math.min(plans.length, 4),
          } as CSSProperties
        }
      >
        {plans.map((plan, index) => (
          <PlanCard key={plan.name} plan={plan} index={index} locale={locale} />
        ))}
      </div>
    )
  }

  return (
    <section
      id='pricing'
      className='home-soft-band mt-10 scroll-mt-24 pt-10 pb-10 md:pt-12 md:pb-12'
    >
      <div className={HOME_CONTAINER}>
        <AnimateInView animation='fade-up'>
          <SectionHeading
            index='04'
            label={t('home.section.pricing')}
            title={
              plans.length > 0
                ? t('home.pricing.title', { count: plans.length })
                : t('home.pricing.heading')
            }
            description={<p>{t('home.pricing.subtitle')}</p>}
            className='mb-4'
          />
          <div className='border-border/70 flex flex-wrap items-center gap-x-4 gap-y-1 border-b pb-3 text-[12px]'>
            <span className='text-foreground inline-flex items-center gap-1.5 font-medium'>
              <Coins className='size-3.5' strokeWidth={2} aria-hidden='true' />
              {t('home.pricing.basis')}
            </span>
            <span className='text-muted-foreground'>
              {t('home.pricing.basisNote')}
            </span>
          </div>
        </AnimateInView>

        <AnimateInView animation='fade-up' className='mt-4'>
          {plansContent}
        </AnimateInView>

        {showComparison && (
          <AnimateInView
            animation='fade-up'
            className='bg-card mt-3 rounded-lg border px-5 py-4'
          >
            <p className='text-muted-foreground text-[11.5px]'>
              {t('home.pricing.comparison.title')}
            </p>
            <div className='mt-1 flex flex-wrap items-center justify-between gap-x-6 gap-y-2'>
              <p className='flex flex-wrap items-center gap-x-3 gap-y-1 text-[13px]'>
                <span className='text-muted-foreground'>
                  {t('home.pricing.comparison.official')}
                </span>
                <strong className='text-foreground text-[22px] leading-none font-bold tabular-nums'>
                  {listPrice}
                </strong>
                <ArrowRight
                  className='text-muted-foreground size-4'
                  aria-hidden='true'
                />
                <span className='text-muted-foreground'>
                  {systemName} · {recommended.name}
                </span>
                <strong className='home-savings text-[22px] leading-none font-bold tabular-nums'>
                  ≈ {formatCurrencyFromUSD(recommended.exampleCost, { locale })}
                </strong>
              </p>
              <p className='flex items-center gap-2 text-[13px]'>
                <span className='text-muted-foreground'>
                  {t('home.pricing.comparison.savings')}
                </span>
                <strong className='home-savings text-[22px] leading-none font-bold tabular-nums'>
                  {formatPercent((1 - recommended.ratio) * 100)}
                </strong>
              </p>
            </div>
          </AnimateInView>
        )}

        <p className='text-muted-foreground mt-4 text-[11.5px] leading-relaxed'>
          {t('home.pricing.explanation')}
        </p>

        <div className='bg-card mt-4 flex flex-col gap-4 rounded-lg border px-5 py-4 sm:flex-row sm:items-center sm:justify-between'>
          <div className='flex items-start gap-3'>
            <Building2
              className='text-foreground mt-0.5 size-5 shrink-0'
              strokeWidth={1.8}
              aria-hidden='true'
            />
            <div>
              <h3 className='text-foreground text-[15px] font-bold'>
                {t('home.pricing.enterprise.title')}
              </h3>
              <p className='text-muted-foreground mt-0.5 text-[12.5px]'>
                {t('home.pricing.enterprise.desc')}
              </p>
            </div>
          </div>
          <Button
            variant='outline'
            className='group shrink-0 rounded-md'
            render={<Link to='/about' />}
          >
            {t('home.pricing.enterprise.cta')}
            <ArrowRight
              className='transition-transform duration-200 group-hover:translate-x-0.5'
              aria-hidden='true'
            />
          </Button>
        </div>
      </div>
    </section>
  )
}
