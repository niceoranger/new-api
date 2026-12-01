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
import { CherryStudio } from '@lobehub/icons'
import { Link } from '@tanstack/react-router'
import { ArrowRight, BarChart3, Settings, Zap } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { AnimateInView } from '@/components/animate-in-view'

const MoreIcon = () => (
  <svg
    className='text-muted-foreground size-5 shrink-0'
    viewBox='0 0 24 24'
    fill='none'
    xmlns='http://www.w3.org/2000/svg'
    aria-hidden='true'
  >
    <circle cx='6' cy='12' r='2' fill='currentColor' />
    <circle cx='12' cy='12' r='2' fill='currentColor' />
    <circle cx='18' cy='12' r='2' fill='currentColor' />
  </svg>
)

export function HowItWorks() {
  const { t } = useTranslation()

  const steps = [
    {
      num: '01',
      featured: false,
      title: t('Configure'),
      desc: t(
        'Add your API keys, set up channels and configure access permissions'
      ),
      icon: <Settings className='text-primary size-5' strokeWidth={1.8} />,
    },
    {
      num: '02',
      featured: true,
      title: t('Connect'),
      desc: t(
        'Connect through OpenAI, Claude, Gemini, and other compatible API routes'
      ),
      icon: <Zap className='text-primary size-5' strokeWidth={1.8} />,
    },
    {
      num: '03',
      featured: false,
      title: t('Monitor'),
      desc: t('Track usage, costs and performance with real-time analytics'),
      icon: (
        <BarChart3
          className='size-5 text-[#199D95] dark:text-teal-300'
          strokeWidth={1.8}
        />
      ),
    },
  ]

  return (
    <section
      id='how-it-works'
      className='jiji-soft-band border-border relative z-10 scroll-mt-24 border-y py-20 md:py-24'
    >
      <div className='mx-auto max-w-[1180px] px-6'>
        <AnimateInView className='mb-10 flex flex-col justify-between gap-4 sm:flex-row sm:items-end'>
          <div>
            <div className='text-muted-foreground mb-2.5 flex items-center gap-2 font-mono text-[11px] font-medium tracking-[0.14em] uppercase'>
              <span className='text-primary font-semibold'>04</span>
              <span className='text-border' aria-hidden='true'>
                |
              </span>
              <span>{t('How It Works')}</span>
            </div>
            <h2 className='text-foreground text-[28px] leading-tight font-bold tracking-[-0.02em] md:text-[34px]'>
              {t('Three steps to get started')}
            </h2>
          </div>

          <Link
            to='/pricing'
            className='text-primary inline-flex shrink-0 items-center gap-1 text-sm font-medium transition-opacity hover:opacity-80'
          >
            <span>{t('View Pricing')}</span>
            <ArrowRight className='size-4' aria-hidden='true' />
          </Link>
        </AnimateInView>

        <div className='grid gap-4 md:grid-cols-3'>
          {steps.map((step, i) => (
            <AnimateInView
              key={step.num}
              delay={i * 70}
              animation='fade-up'
              className={
                step.featured
                  ? 'bg-card border-primary/55 relative flex flex-col justify-between rounded-xl border p-6 shadow-[0_14px_34px_-18px_rgba(36,117,232,0.28)] md:p-7'
                  : 'jiji-card relative flex flex-col justify-between rounded-xl p-6 md:p-7'
              }
            >
              <div>
                <div className='mb-5 flex items-center justify-between'>
                  <span
                    className={
                      step.featured
                        ? 'bg-primary text-primary-foreground rounded-full px-3 py-0.5 font-mono text-[11px] font-semibold tracking-[0.12em]'
                        : 'bg-accent text-accent-foreground rounded-full px-3 py-0.5 font-mono text-[11px] font-semibold tracking-[0.12em]'
                    }
                  >
                    STEP {step.num}
                  </span>
                  <div className='bg-muted flex size-10 items-center justify-center rounded-lg'>
                    {step.icon}
                  </div>
                </div>
                <h3 className='text-foreground mb-2 text-lg font-semibold tracking-tight'>
                  {step.title}
                </h3>
                <p className='text-muted-foreground text-[13.5px] leading-relaxed'>
                  {step.desc}
                </p>
              </div>
            </AnimateInView>
          ))}
        </div>

        {/* Full-width Supported Applications Banner (jiji.cc section 04 bottom strip) */}
        <AnimateInView
          animation='fade-up'
          className='border-border bg-card mt-5 flex flex-col items-start justify-between gap-4 rounded-xl border px-6 py-5 md:flex-row md:items-center'
        >
          <div>
            <div className='text-foreground text-sm font-semibold'>
              {t('Supported Applications')}
            </div>
            <p className='text-muted-foreground mt-0.5 text-xs leading-relaxed'>
              {t(
                'Supports one-click configuration and perfectly adapts to NewAPI multi-protocol configuration.'
              )}
            </p>
          </div>
          <div className='flex flex-wrap items-center gap-2.5'>
            <a
              href='https://cherry-ai.com'
              target='_blank'
              rel='noopener noreferrer'
              className='border-border bg-background hover:border-primary/50 hover:bg-accent text-foreground flex items-center gap-2 rounded-full border px-4 py-1.5 text-xs font-medium transition-colors'
            >
              <CherryStudio.Color size={18} className='shrink-0' />
              <span>Cherry Studio</span>
            </a>
            <a
              href='https://ccswitch.io'
              target='_blank'
              rel='noopener noreferrer'
              className='border-border bg-background hover:border-primary/50 hover:bg-accent text-foreground flex items-center gap-2 rounded-full border px-4 py-1.5 text-xs font-medium transition-colors'
            >
              <img
                src='https://ccswitch.io/favicon.png'
                alt='CC Switch'
                className='size-4.5 shrink-0 rounded object-contain'
                onError={(e) => {
                  e.currentTarget.style.display = 'none'
                  const fallback = e.currentTarget.nextSibling as HTMLElement
                  if (fallback) fallback.style.display = 'flex'
                }}
              />
              <span
                style={{ display: 'none' }}
                className='bg-accent text-primary size-4.5 shrink-0 items-center justify-center rounded text-[9px] font-bold'
              >
                CC
              </span>
              <span>CC Switch</span>
            </a>
            <div className='border-border bg-background text-muted-foreground flex cursor-default items-center gap-1.5 rounded-full border px-4 py-1.5 text-xs font-medium'>
              <MoreIcon />
              <span>{t('More Apps')}</span>
            </div>
          </div>
        </AnimateInView>
      </div>
    </section>
  )
}
