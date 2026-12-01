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
import { ArrowDown, ArrowRight, BookOpen, CheckCircle2 } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { useStatus } from '@/hooks/use-status'

import { HeroTerminalDemo } from '../hero-terminal-demo'

interface HeroProps {
  className?: string
  isAuthenticated?: boolean
}

export function Hero(props: HeroProps) {
  const { t } = useTranslation()
  const { status } = useStatus()
  const docsUrl =
    (status?.docs_link as string | undefined) || 'https://docs.newapi.pro'

  const trustHighlights = [
    t('Multi-protocol Compatible'),
    t('Transparent Billing'),
    t('home.hero.highAvailability'),
  ]

  const renderDocsButton = () => {
    const isExternal = docsUrl.startsWith('http')
    const buttonClassName =
      'group inline-flex h-11 items-center gap-1.5 rounded-[10px] border-border bg-card px-5 text-sm font-medium text-foreground transition-colors hover:border-primary/60 hover:bg-accent hover:text-primary'

    if (isExternal) {
      return (
        <Button
          variant='outline'
          className={buttonClassName}
          render={
            <a href={docsUrl} target='_blank' rel='noopener noreferrer' />
          }
        >
          <BookOpen className='size-4' aria-hidden='true' />
          <span>{t('Docs')}</span>
        </Button>
      )
    }
    return (
      <Button
        variant='outline'
        className={buttonClassName}
        render={<Link to={docsUrl} />}
      >
        <BookOpen className='size-4' aria-hidden='true' />
        <span>{t('Docs')}</span>
      </Button>
    )
  }

  return (
    <section
      id='top'
      className='jiji-hero-bg relative z-10 overflow-hidden pt-28 pb-16 md:pt-32 md:pb-20'
    >
      {/* Subtle curved atmospheric orbital line art inspired by jiji.cc */}
      <svg
        aria-hidden='true'
        viewBox='0 0 1440 720'
        fill='none'
        className='pointer-events-none absolute inset-x-0 top-0 -z-10 h-full w-full opacity-55 dark:opacity-25'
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

      <div className='mx-auto grid max-w-[1180px] grid-cols-1 items-center gap-12 px-6 lg:grid-cols-12 lg:gap-10'>
        {/* Left Column: Segmented eyebrow, crystal-blue Hero title, CTAs, trust checks */}
        <div className='flex flex-col items-start text-left lg:col-span-6'>
          <div
            className='landing-animate-fade-up border-border bg-card text-muted-foreground mb-6 inline-flex items-center gap-2.5 rounded-full border px-3.5 py-1.5 text-xs opacity-0 shadow-[0_2px_10px_rgba(25,53,74,0.04)]'
            style={{ animationDelay: '0ms' }}
          >
            <span className='inline-flex items-center gap-1.5 font-semibold text-[#2475E8] dark:text-[#82BFF8]'>
              <span className='size-1.5 rounded-full bg-[#199D95] dark:bg-teal-400' />
              <span>AI API Gateway</span>
            </span>
            <span className='text-border' aria-hidden='true'>
              |
            </span>
            <span>{t('AI Application Infrastructure Foundation')}</span>
          </div>

          <h1
            className='landing-animate-fade-up text-[clamp(2.25rem,3.8vw,3.35rem)] leading-[1.14] font-bold tracking-[-0.025em] text-balance opacity-0'
            style={{ animationDelay: '60ms' }}
          >
            <span className='text-foreground block'>
              {t('Unified API Gateway for')}
            </span>
            <span className='jiji-crystal-text mt-1 inline-block pb-1 tracking-[-0.03em] sm:-skew-x-3'>
              {t('Vast Range of AI Models')}
            </span>
          </h1>

          <p
            className='landing-animate-fade-up text-muted-foreground mt-5 max-w-xl text-[15.5px] leading-[1.8] text-pretty opacity-0'
            style={{ animationDelay: '120ms' }}
          >
            {t(
              'Access a vast selection of models via a standard, unified API protocol. Power AI applications, manage digital assets, and connect the Future.'
            )}
          </p>

          <div
            className='landing-animate-fade-up mt-8 flex flex-wrap items-center gap-3 opacity-0'
            style={{ animationDelay: '180ms' }}
          >
            {props.isAuthenticated ? (
              <>
                <Button
                  className='group h-11 rounded-[10px] px-6 text-sm font-semibold shadow-xs transition-all duration-200 hover:-translate-y-0.5'
                  render={<Link to='/dashboard' />}
                >
                  {t('Go to Dashboard')}
                  <ArrowRight
                    className='ml-1.5 size-4 transition-transform duration-200 group-hover:translate-x-0.5'
                    aria-hidden='true'
                  />
                </Button>
                {renderDocsButton()}
              </>
            ) : (
              <>
                <Button
                  className='group h-11 rounded-[10px] px-6 text-sm font-semibold shadow-xs transition-all duration-200 hover:-translate-y-0.5'
                  render={<Link to='/sign-up' />}
                >
                  {t('Get Started')}
                  <ArrowRight
                    className='ml-1.5 size-4 transition-transform duration-200 group-hover:translate-x-0.5'
                    aria-hidden='true'
                  />
                </Button>
                <Button
                  variant='outline'
                  className='border-border bg-card text-foreground hover:border-primary/60 hover:bg-accent hover:text-primary h-11 rounded-[10px] px-5 text-sm font-medium transition-colors'
                  render={<a href='#observatory' />}
                >
                  <span>{t('Core Features')}</span>
                  <ArrowDown className='ml-1 size-3.5' aria-hidden='true' />
                </Button>
                {renderDocsButton()}
              </>
            )}
          </div>

          {/* Three concise micro-trust indicators */}
          <div
            className='landing-animate-fade-up text-muted-foreground mt-8 flex flex-wrap items-center gap-x-5 gap-y-2 text-xs opacity-0'
            style={{ animationDelay: '240ms' }}
          >
            {trustHighlights.map((label) => (
              <span key={label} className='inline-flex items-center gap-1.5'>
                <CheckCircle2
                  className='size-3.5 shrink-0 text-[#199D95] dark:text-teal-400'
                  aria-hidden='true'
                />
                <span>{label}</span>
              </span>
            ))}
          </div>
        </div>

        {/* Right Column: Light-harmonized interactive API Workbench */}
        <div
          className='landing-animate-fade-up opacity-0 lg:col-span-6'
          style={{ animationDelay: '200ms' }}
        >
          <HeroTerminalDemo />
        </div>
      </div>
    </section>
  )
}
