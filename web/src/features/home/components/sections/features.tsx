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
  Activity,
  ArrowRight,
  ArrowUpRight,
  Check,
  Code,
  DollarSign,
  Gauge,
  Shield,
  Users,
  Zap,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { AnimateInView } from '@/components/animate-in-view'
import { getLobeIcon } from '@/lib/lobe-icon'

interface FeaturesProps {
  className?: string
}

const OBSERVATORY_CHANNELS = [
  {
    code: 'CH.01',
    name: 'OpenAI Chat',
    icon: 'OpenAI',
    route: '/v1/chat/completions',
    latency: '142ms',
    sparkline: '0,22 22,19 44,21 66,15 88,16 110,12 132,14',
    stroke: '#199D95',
    bars: [true, true, true, true, true, true],
  },
  {
    code: 'CH.02',
    name: 'Responses API',
    icon: 'OpenAI',
    route: '/v1/responses',
    latency: '168ms',
    sparkline: '0,24 22,18 44,19 66,17 88,13 110,15 132,11',
    stroke: '#2475E8',
    bars: [true, true, true, true, true, true],
  },
  {
    code: 'CH.03',
    name: 'Anthropic Messages',
    icon: 'Claude.Color',
    route: '/v1/messages',
    latency: '156ms',
    sparkline: '0,20 22,22 44,16 66,18 88,14 110,13 132,12',
    stroke: '#308D97',
    bars: [true, true, true, true, true, true],
  },
  {
    code: 'CH.04',
    name: 'Gemini Native',
    icon: 'Gemini.Color',
    route: '/v1beta/models',
    latency: '93ms',
    sparkline: '0,18 22,15 44,17 66,12 88,14 110,10 132,9',
    stroke: '#2475E8',
    bars: [true, true, true, true, true, true],
  },
] as const

export function Features(_props: FeaturesProps) {
  const { t } = useTranslation()

  const whyCards = [
    {
      num: '01',
      washClass: 'jiji-wash-mint',
      iconBg:
        'bg-teal-500/12 text-[#199D95] dark:bg-teal-400/15 dark:text-teal-300',
      icon: <Zap className='size-5' strokeWidth={1.8} />,
      title: t('Lightning Fast'),
      points: [
        t('home.why.fast.1'),
        t('home.why.fast.2'),
        t('home.why.fast.3'),
      ],
    },
    {
      num: '02',
      washClass: 'jiji-wash-slate',
      iconBg:
        'bg-slate-500/12 text-foreground dark:bg-slate-400/15 dark:text-slate-200',
      icon: <Shield className='size-5' strokeWidth={1.8} />,
      title: t('Secure & Reliable'),
      points: [
        t('home.why.secure.1'),
        t('home.why.secure.2'),
        t('home.why.secure.3'),
      ],
    },
    {
      num: '03',
      washClass: 'jiji-wash-blue',
      iconBg:
        'bg-[#EDF5FF] text-[#2475E8] dark:bg-[#244255] dark:text-[#82BFF8]',
      icon: <Code className='size-5' strokeWidth={1.8} />,
      title: t('Developer Friendly'),
      points: [t('home.why.dev.1'), t('home.why.dev.2'), t('home.why.dev.3')],
    },
  ]

  const services = [
    {
      id: 'perf',
      icon: <Gauge className='text-primary size-4' strokeWidth={1.8} />,
      title: t('High Performance'),
      subtitle: 'SSE & WebSocket Relay',
      desc: t('Support for high concurrency with automatic load balancing'),
      href: '/pricing' as const,
    },
    {
      id: 'billing',
      icon: (
        <DollarSign
          className='size-4 text-[#199D95] dark:text-teal-300'
          strokeWidth={1.8}
        />
      ),
      title: t('Transparent Billing'),
      subtitle: 'Real-time Token Metering',
      desc: t('Pay-as-you-go with real-time usage monitoring'),
      href: '/pricing' as const,
    },
    {
      id: 'team',
      icon: <Users className='text-primary size-4' strokeWidth={1.8} />,
      title: t('Team Collaboration'),
      subtitle: 'RBAC & Scoped Keys',
      desc: t('Multi-user management with flexible permission allocation'),
      href: '/sign-up' as const,
    },
    {
      id: 'reliability',
      icon: (
        <Activity
          className='size-4 text-[#199D95] dark:text-teal-300'
          strokeWidth={1.8}
        />
      ),
      title: t('home.services.stability.title'),
      subtitle: 'Auto Failover & Retry',
      desc: t('home.services.stability.desc'),
      href: '/pricing' as const,
    },
  ]

  return (
    <div className='bg-background relative z-10'>
      {/* ── 01 | PROTOCOL OBSERVATORY (inspired by jiji.cc observatory) ── */}
      <section id='observatory' className='scroll-mt-24 py-16 md:py-20'>
        <div className='mx-auto max-w-[1180px] px-6'>
          <AnimateInView
            animation='fade-up'
            className='border-border bg-card relative overflow-hidden rounded-2xl border p-6 shadow-[0_14px_38px_-24px_rgba(25,53,74,0.14)] md:p-8'
          >
            {/* Subtle corner ocean-mint ambient wash */}
            <div
              aria-hidden='true'
              className='pointer-events-none absolute -top-24 right-0 h-56 w-96 rounded-full opacity-45 blur-3xl dark:opacity-25'
              style={{
                background:
                  'radial-gradient(circle, rgba(25, 157, 149, 0.22) 0%, rgba(36, 117, 232, 0.12) 55%, transparent 75%)',
              }}
            />

            {/* Observatory Header Strip */}
            <div className='border-border mb-6 flex flex-wrap items-center justify-between gap-3 border-b pb-5'>
              <div className='flex flex-wrap items-center gap-3'>
                <span className='text-foreground font-mono text-xs font-semibold tracking-[0.14em] uppercase'>
                  PROTOCOL OBSERVATORY{' '}
                  <span className='text-primary'>/ 01</span>
                </span>
                <span className='border-border bg-muted text-muted-foreground rounded-full border px-2.5 py-0.5 font-mono text-[10px] tracking-[0.12em] uppercase'>
                  MULTI-PROTOCOL
                </span>
              </div>

              <div className='flex items-center gap-2 font-mono text-xs text-[#199D95] dark:text-teal-300'>
                <span className='relative flex size-2'>
                  <span className='absolute inline-flex h-full w-full animate-ping rounded-full bg-[#199D95] opacity-65 dark:bg-teal-400' />
                  <span className='relative inline-flex size-2 rounded-full bg-[#199D95] dark:bg-teal-400' />
                </span>
                <span>{t('home.observatory.live')}</span>
              </div>
            </div>

            {/* 4-Column Protocol Channel Cards */}
            <div className='grid grid-cols-1 gap-3.5 sm:grid-cols-2 lg:grid-cols-4'>
              {OBSERVATORY_CHANNELS.map((ch) => (
                <div
                  key={ch.code}
                  className='jiji-card bg-background/70 flex flex-col justify-between rounded-xl p-4'
                >
                  <div>
                    <div className='mb-3 flex items-center justify-between gap-2'>
                      <span className='text-muted-foreground font-mono text-[11px] font-semibold tracking-wider'>
                        {ch.code}
                      </span>
                      <span className='inline-flex items-center gap-1 rounded-full bg-teal-500/10 px-2 py-0.5 text-[10.5px] font-medium text-[#199D95] dark:bg-teal-400/15 dark:text-teal-300'>
                        <span className='size-1.5 rounded-full bg-[#199D95] dark:bg-teal-400' />
                        {t('home.observatory.statusOk')}
                      </span>
                    </div>

                    <div className='flex items-center gap-2.5'>
                      <span className='border-border bg-card flex size-8 shrink-0 items-center justify-center rounded-lg border'>
                        {getLobeIcon(ch.icon, 18)}
                      </span>
                      <div className='min-w-0'>
                        <h3 className='text-foreground truncate text-sm font-semibold'>
                          {ch.name}
                        </h3>
                        <code className='text-muted-foreground block truncate font-mono text-[11px]'>
                          {ch.route}
                        </code>
                      </div>
                    </div>
                  </div>

                  <div className='mt-5'>
                    <div className='mb-2 flex items-baseline justify-between'>
                      <span className='text-foreground font-mono text-2xl font-bold tracking-tight tabular-nums'>
                        {ch.latency}
                      </span>
                      <svg
                        viewBox='0 0 132 28'
                        className='h-6 w-24'
                        aria-hidden='true'
                      >
                        <polyline
                          fill='none'
                          stroke={ch.stroke}
                          strokeWidth='1.8'
                          strokeLinecap='round'
                          strokeLinejoin='round'
                          points={ch.sparkline}
                        />
                      </svg>
                    </div>
                    <div className='grid grid-cols-6 gap-1'>
                      {ch.bars.map((ok, idx) => (
                        <span
                          key={`${ch.code}-${String(idx)}`}
                          className={
                            ok
                              ? 'h-1.5 rounded-full bg-[#199D95]/75 dark:bg-teal-400/75'
                              : 'bg-border h-1.5 rounded-full'
                          }
                        />
                      ))}
                    </div>
                  </div>
                </div>
              ))}
            </div>

            {/* Observatory Bottom Telemetry Summary */}
            <div className='border-border mt-6 flex flex-wrap items-center justify-between gap-4 border-t pt-5'>
              <div className='flex flex-wrap items-center gap-x-8 gap-y-2 font-mono text-xs'>
                <div className='flex items-center gap-2'>
                  <span className='text-muted-foreground'>
                    {t('home.observatory.protocols')}
                  </span>
                  <span className='text-foreground font-bold'>04</span>
                </div>
                <div className='flex items-center gap-2'>
                  <span className='text-muted-foreground'>
                    {t('home.observatory.avgLatency')}
                  </span>
                  <span className='font-bold text-[#199D95] dark:text-teal-300'>
                    139ms
                  </span>
                </div>
                <div className='flex items-center gap-2'>
                  <span className='text-muted-foreground'>
                    {t('home.observatory.streaming')}
                  </span>
                  <span className='text-foreground font-bold'>100%</span>
                </div>
                <div className='flex items-center gap-2'>
                  <span className='text-muted-foreground'>
                    {t('home.observatory.failover')}
                  </span>
                  <span className='text-primary font-bold'>Active</span>
                </div>
              </div>

              <Link
                to='/pricing'
                className='border-border bg-background text-foreground hover:border-primary/60 hover:bg-accent hover:text-primary inline-flex items-center gap-1 rounded-full border px-3.5 py-1.5 text-xs font-medium transition-colors'
              >
                <span>{t('View Pricing')}</span>
                <ArrowUpRight className='size-3.5' aria-hidden='true' />
              </Link>
            </div>
          </AnimateInView>
        </div>
      </section>

      {/* ── 02 | WHY CHOOSE US (3-column pastel wash cards with watermark numerals) ── */}
      <section id='advantages' className='scroll-mt-24 py-16 md:py-20'>
        <div className='mx-auto max-w-[1180px] px-6'>
          <AnimateInView className='mb-10 max-w-2xl'>
            <div className='text-muted-foreground mb-2.5 flex items-center gap-2 font-mono text-[11px] font-medium tracking-[0.14em] uppercase'>
              <span className='text-primary font-semibold'>02</span>
              <span className='text-border' aria-hidden='true'>
                |
              </span>
              <span>{t('Core Features')}</span>
            </div>
            <h2 className='text-foreground text-[28px] leading-tight font-bold tracking-[-0.02em] md:text-[34px]'>
              {t('home.why.title')}
            </h2>
            <p className='text-muted-foreground mt-2.5 text-[14.5px] leading-relaxed'>
              {t('home.why.subtitle')}
            </p>
          </AnimateInView>

          <div className='grid grid-cols-1 gap-4 md:grid-cols-3'>
            {whyCards.map((card, i) => (
              <AnimateInView
                key={card.num}
                delay={i * 70}
                animation='fade-up'
                className={`jiji-card relative overflow-hidden rounded-xl p-6 md:p-7 ${card.washClass}`}
              >
                <span
                  aria-hidden='true'
                  className='text-foreground/[0.06] pointer-events-none absolute top-4 right-5 font-mono text-5xl font-bold select-none'
                >
                  {card.num}
                </span>

                <div
                  className={`mb-5 flex size-10 items-center justify-center rounded-lg ${card.iconBg}`}
                >
                  {card.icon}
                </div>

                <h3 className='text-foreground mb-4 text-lg font-semibold tracking-tight'>
                  {card.title}
                </h3>

                <ul className='space-y-3'>
                  {card.points.map((point) => (
                    <li
                      key={point}
                      className='text-muted-foreground flex items-start gap-2.5 text-[13.5px] leading-relaxed'
                    >
                      <span className='mt-0.5 flex size-4 shrink-0 items-center justify-center rounded-full bg-teal-500/12 text-[#199D95] dark:bg-teal-400/15 dark:text-teal-300'>
                        <Check className='size-2.5' strokeWidth={3} />
                      </span>
                      <span>{point}</span>
                    </li>
                  ))}
                </ul>
              </AnimateInView>
            ))}
          </div>
        </div>
      </section>

      {/* ── 03 | CORE SERVICES (4-column connected cards) ── */}
      <section id='services' className='scroll-mt-24 py-16 md:py-20'>
        <div className='mx-auto max-w-[1180px] px-6'>
          <AnimateInView className='mb-10 max-w-2xl'>
            <div className='text-muted-foreground mb-2.5 flex items-center gap-2 font-mono text-[11px] font-medium tracking-[0.14em] uppercase'>
              <span className='text-primary font-semibold'>03</span>
              <span className='text-border' aria-hidden='true'>
                |
              </span>
              <span>OUR SERVICES</span>
            </div>
            <h2 className='text-foreground text-[28px] leading-tight font-bold tracking-[-0.02em] md:text-[34px]'>
              {t('home.services.title')}
            </h2>
            <p className='text-muted-foreground mt-2.5 text-[14.5px] leading-relaxed'>
              {t('home.services.subtitle')}
            </p>
          </AnimateInView>

          <div className='relative'>
            {/* Subtle horizontal rail connecting the 4 service cards on desktop */}
            <div
              aria-hidden='true'
              className='bg-border pointer-events-none absolute top-11 right-8 left-8 hidden h-px lg:block'
            />

            <div className='grid grid-cols-1 gap-4 sm:grid-cols-2 lg:grid-cols-4'>
              {services.map((service, i) => (
                <AnimateInView
                  key={service.id}
                  delay={i * 60}
                  animation='fade-up'
                >
                  <Link
                    to={service.href}
                    className='jiji-card group relative flex h-full flex-col rounded-xl p-5 hover:-translate-y-0.5'
                  >
                    <div className='mb-4 flex items-center justify-between'>
                      <span className='border-border bg-muted flex size-9 items-center justify-center rounded-lg border'>
                        {service.icon}
                      </span>
                      <span className='border-border text-muted-foreground group-hover:border-primary/50 group-hover:bg-accent group-hover:text-primary flex size-7 items-center justify-center rounded-full border transition-colors'>
                        <ArrowRight className='size-3.5' aria-hidden='true' />
                      </span>
                    </div>
                    <h3 className='text-foreground text-[15.5px] font-semibold tracking-tight'>
                      {service.title}
                    </h3>
                    <span className='text-muted-foreground/80 mt-1 font-mono text-[11px]'>
                      {service.subtitle}
                    </span>
                    <p className='text-muted-foreground mt-2.5 text-[13px] leading-relaxed'>
                      {service.desc}
                    </p>
                  </Link>
                </AnimateInView>
              ))}
            </div>
          </div>
        </div>
      </section>
    </div>
  )
}
