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
  ArrowDown,
  ArrowRight,
  Plug,
  ShieldCheck,
  Waypoints,
  Zap,
} from 'lucide-react'
import { Trans, useTranslation } from 'react-i18next'

import { AnimateInView } from '@/components/animate-in-view'
import { Button } from '@/components/ui/button'
import { usePricingData } from '@/features/pricing/hooks'
import { cn } from '@/lib/utils'

import { HERO_CLAIMS, HOME_CONTAINER } from '../../constants'
import { HeroArt } from '../hero-art'

interface HeroProps {
  isAuthenticated?: boolean
  systemName: string
  logo: string
}

interface HeroMetric {
  /** Fixed i18n key; omitted for the plan count, which follows the published groups */
  valueKey?: string
  labelKey: string
}

const HERO_METRICS: HeroMetric[] = [
  { labelKey: 'home.metric.plansLabel' },
  { valueKey: HERO_CLAIMS.stability, labelKey: 'home.metric.stability' },
  { valueKey: HERO_CLAIMS.routingLatency, labelKey: 'home.metric.routing' },
  { valueKey: HERO_CLAIMS.models, labelKey: 'home.metric.chatgpt' },
]

const PROOF_ICONS = [ShieldCheck, Waypoints, Plug] as const
const PROOF_KEYS = [
  'home.hero.proof.billing',
  'home.hero.proof.protocols',
  'home.hero.proof.tools',
] as const

export function Hero(props: HeroProps) {
  const { t } = useTranslation()
  // Shares the pricing query with the pricing section, so this costs no extra request
  const { usableGroup } = usePricingData()
  const planCount = Object.keys(usableGroup).length
  const primaryTo = props.isAuthenticated ? '/dashboard' : '/sign-up'
  const systemName = props.systemName

  return (
    <section
      id='top'
      className='home-hero-bg relative overflow-hidden pt-24 pb-0 md:pt-28'
    >
      <svg
        aria-hidden='true'
        viewBox='0 0 1440 720'
        fill='none'
        className='pointer-events-none absolute inset-x-0 top-0 h-full w-full'
        preserveAspectRatio='xMidYMid slice'
      >
        <ellipse
          cx='1080'
          cy='270'
          rx='520'
          ry='210'
          transform='rotate(-12 1080 270)'
          stroke='var(--border)'
          strokeWidth='1.1'
        />
        <ellipse
          cx='1040'
          cy='300'
          rx='690'
          ry='290'
          transform='rotate(-8 1040 300)'
          stroke='var(--border)'
          strokeWidth='0.9'
          strokeDasharray='5 7'
        />
        <path
          d='M-40 540 C 340 420, 760 620, 1480 390'
          stroke='var(--border)'
          strokeWidth='1'
        />
      </svg>

      <div className={cn(HOME_CONTAINER, 'relative lg:min-h-[470px]')}>
        <div className='flex flex-col lg:block'>
          <div
            className='landing-animate-fade-up @container relative z-10 lg:w-[54%]'
            style={{ animationDelay: '0ms' }}
          >
            <p className='home-hero-eyebrow mb-4 inline-flex items-center gap-2 rounded-full border px-3 py-1 text-[12px] leading-[1.7] font-medium sm:px-3.5 sm:text-[13px]'>
              <Zap className='size-3.5' strokeWidth={2.2} aria-hidden='true' />
              <span>{t('home.hero.eyebrow')}</span>
              <span
                aria-hidden='true'
                className='home-hero-eyebrow-divider h-3 w-px'
              />
              <span className='home-hero-eyebrow-tag'>
                {t('home.hero.eyebrowTag')}
              </span>
            </p>

            <h1 className='text-foreground text-[clamp(2rem,4.3vw,3.5rem)] leading-[1.23] font-semibold tracking-[-0.015em]'>
              <span className='block'>
                {t('home.hero.intro', { name: systemName })}
              </span>
              <span className='home-hero-focus my-1 block'>
                <svg
                  aria-hidden='true'
                  viewBox='0 0 520 150'
                  fill='none'
                  className='pointer-events-none absolute -inset-x-8 -inset-y-2 h-[calc(100%+1rem)] w-[calc(100%+4rem)]'
                  preserveAspectRatio='none'
                >
                  <ellipse
                    cx='260'
                    cy='78'
                    rx='236'
                    ry='54'
                    transform='rotate(-7 260 78)'
                    stroke='var(--primary)'
                    strokeOpacity='0.45'
                    strokeWidth='1.2'
                  />
                  <circle
                    cx='30'
                    cy='92'
                    r='3'
                    fill='var(--primary)'
                    fillOpacity='0.7'
                  />
                  <path
                    d='M470 18 l3.2 9.3 9.3 3.2 -9.3 3.2 -3.2 9.3 -3.2 -9.3 -9.3 -3.2 9.3 -3.2z'
                    fill='var(--primary)'
                  />
                </svg>
                <span
                  className='home-hero-quote home-hero-quote-open'
                  aria-hidden='true'
                >
                  {t('home.hero.quoteOpen')}
                </span>
                <span
                  className='home-crystal-word'
                  // Longer Latin phrases get the smaller, column-relative size
                  data-long={
                    t('home.hero.focus').length >= 6 ? 'true' : 'false'
                  }
                >
                  {t('home.hero.focus')}
                </span>
                <span
                  className='home-hero-quote home-hero-quote-close'
                  aria-hidden='true'
                >
                  {t('home.hero.quoteClose')}
                </span>
                <span className='text-muted-foreground ml-3 text-[0.55em] font-normal'>
                  {t('home.hero.connector')}
                </span>
              </span>
              <span className='block'>
                {t('home.hero.tail')}{' '}
                <span className='text-primary'>
                  {t('home.hero.tailAccent')}
                </span>{' '}
                {t('home.hero.tailEnd')}
              </span>
            </h1>

            <p className='text-foreground/90 mt-5 text-[16px] leading-[1.75]'>
              <Trans
                i18nKey='home.hero.headline'
                components={{
                  strong: (
                    <strong className='decoration-primary/40 underline underline-offset-4' />
                  ),
                }}
              />
            </p>
            <p className='text-muted-foreground mt-1.5 text-[15px] leading-[1.8]'>
              <Trans
                i18nKey='home.hero.headlineDetail'
                components={{
                  strong: <strong className='text-foreground font-semibold' />,
                }}
              />
            </p>
            <p className='text-muted-foreground mt-4 text-[14px] leading-[1.8]'>
              <Trans
                i18nKey='home.hero.description'
                components={{
                  strong: <strong className='text-foreground font-semibold' />,
                }}
              />
            </p>

            <div className='mt-7 flex flex-wrap gap-3'>
              <Button
                className='group home-pill-button h-[46px] rounded-full px-6 text-[14px] font-medium'
                render={<Link to={primaryTo} />}
              >
                {t('home.hero.ctaPrimary')}
                <ArrowRight
                  className='transition-transform duration-200 group-hover:translate-x-0.5'
                  aria-hidden='true'
                />
              </Button>
              <Button
                variant='outline'
                className='home-pill-button-secondary h-[46px] rounded-full px-6 text-[14px] font-medium'
                render={<a href='#observatory' />}
              >
                {t('home.hero.ctaSecondary')}
                <ArrowDown className='size-4' aria-hidden='true' />
              </Button>
            </div>

            <ul className='text-muted-foreground mt-5 flex flex-wrap items-center gap-x-5 gap-y-2 text-[12px]'>
              {PROOF_KEYS.map((key, index) => {
                const Icon = PROOF_ICONS[index]
                return (
                  <li key={key} className='inline-flex items-center gap-1.5'>
                    <Icon
                      className='text-primary size-3.5'
                      strokeWidth={2}
                      aria-hidden='true'
                    />
                    <span>{t(key)}</span>
                  </li>
                )
              })}
            </ul>
          </div>

          <div
            className='landing-animate-fade-up relative z-0 mt-6 lg:absolute lg:top-2 lg:right-[-4%] lg:mt-0 lg:w-[52%]'
            style={{ animationDelay: '120ms' }}
          >
            <HeroArt logo={props.logo} />
          </div>
        </div>

        <div className='home-launch' aria-hidden='true'>
          <div className='mb-2.5 flex items-center justify-between text-[12px]'>
            <span className='text-muted-foreground'>
              {t('home.hero.launch.label')}
            </span>
            <span className='text-primary font-semibold tabular-nums'>
              100%
            </span>
          </div>
          <div className='home-launch-track'>
            <span className='home-launch-fill' />
            <span className='home-launch-rider'>
              <img
                src={props.logo}
                alt=''
                className='size-full object-contain'
              />
            </span>
          </div>
        </div>
      </div>

      <div className={cn(HOME_CONTAINER, 'relative z-10')}>
        <AnimateInView animation='fade-up'>
          <div className='grid grid-cols-2 border-t md:grid-cols-4 lg:grid-cols-[1fr_1fr_1fr_1.18fr] lg:divide-x'>
            {HERO_METRICS.map((metric) => {
              let displayValue = '—'
              if (metric.valueKey) {
                displayValue = t(metric.valueKey)
              } else if (planCount > 0) {
                displayValue = t('home.metric.plansValue', { count: planCount })
              }
              return (
                <div
                  key={metric.labelKey}
                  className='flex flex-col items-center gap-0.5 py-5 text-center lg:py-6'
                >
                  <strong className='text-foreground text-[20px] leading-tight font-bold md:text-[25px] lg:text-[22px]'>
                    {displayValue}
                  </strong>
                  <span className='text-muted-foreground text-[11.5px] md:text-xs'>
                    {t(metric.labelKey)}
                  </span>
                </div>
              )
            })}
          </div>
        </AnimateInView>
      </div>
    </section>
  )
}
