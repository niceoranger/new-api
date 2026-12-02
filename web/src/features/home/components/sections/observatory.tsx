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
  ArrowUpRight,
  Info,
  type LucideIcon,
  Radio,
  Repeat,
  Server,
  Waypoints,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { AnimateInView } from '@/components/animate-in-view'
import { getLobeIcon } from '@/lib/lobe-icon'
import { cn } from '@/lib/utils'

import {
  CAPABILITY_KEYS,
  HOME_WIDE_CONTAINER,
  OBSERVATORY_CHANNELS,
  type ObservatoryChannel,
} from '../../constants'

interface ObservatoryStat {
  icon: LucideIcon
  labelKey: string
  value: string
}

const OBSERVATORY_STATS: ObservatoryStat[] = [
  { icon: Waypoints, labelKey: 'home.observatory.stat.protocols', value: '04' },
  { icon: Server, labelKey: 'home.observatory.stat.providers', value: '50+' },
  { icon: Radio, labelKey: 'home.observatory.stat.streaming', value: 'SSE' },
  { icon: Repeat, labelKey: 'home.observatory.stat.failover', value: '24/7' },
]

const OBSERVATORY_LEGEND = [
  'home.observatory.legend.ready',
  'home.observatory.legend.passthrough',
  'home.observatory.legend.failover',
  'home.observatory.legend.usage',
] as const

// Legend dots reuse the panel's status colours in order
const LEGEND_DOT_CLASSES = [
  'bg-emerald-500',
  'bg-sky-400',
  'bg-amber-400',
  'bg-slate-400',
] as const

function ChannelCard(props: { channel: ObservatoryChannel }) {
  const { t } = useTranslation()
  const channel = props.channel

  return (
    <article
      data-testid='home-observatory-channel'
      className='bg-card/75 home-obs-card flex min-w-0 flex-col rounded-xl border p-3'
    >
      <div className='flex items-center justify-between gap-2'>
        <span className='home-obs-muted font-mono text-[11px] font-semibold tracking-wider'>
          {channel.code}
        </span>
        <span className='inline-flex items-center gap-1 rounded-full bg-emerald-500/10 px-2 py-0.5 text-[10.5px] font-medium text-emerald-700 dark:text-emerald-300'>
          <span
            aria-hidden='true'
            className='size-1.5 rounded-full bg-emerald-500'
          />
          {t('home.observatory.statusOk')}
        </span>
      </div>

      <h3 className='mt-2 text-[15px] leading-snug font-bold text-(--obs-ink)'>
        {channel.title}
      </h3>

      <div className='home-obs-terminal relative mt-2.5 overflow-hidden rounded-lg p-3 font-mono text-[11px] leading-[1.7]'>
        <p className='flex gap-2'>
          <span className='shrink-0 text-emerald-300'>POST</span>
          <span className='truncate'>{channel.route}</span>
        </p>
        <p className='truncate opacity-70'>{channel.authLine}</p>
        <p className='truncate pr-10 opacity-70'>{channel.bodyLine}</p>
        <span className='absolute right-2.5 bottom-2 flex size-8 items-center justify-center rounded-lg bg-white/10'>
          {getLobeIcon(channel.upstream[0], 18)}
        </span>
      </div>

      <dl className='mt-3 space-y-2 text-[12px]'>
        <div className='flex items-center justify-between gap-2'>
          <dt className='home-obs-muted shrink-0'>
            {t('home.observatory.clients')}
          </dt>
          <dd
            className='truncate font-mono text-[11px]'
            title={channel.clients}
          >
            {channel.clients}
          </dd>
        </div>
        <div className='flex items-start justify-between gap-2 border-t pt-2'>
          <dt className='home-obs-muted shrink-0'>
            {t('home.observatory.capabilities')}
          </dt>
          <dd className='flex flex-wrap justify-end gap-1'>
            {channel.capabilities.map((capability) => (
              <span
                key={capability}
                className='home-obs-chip rounded-md border px-1.5 py-0.5 text-[10.5px]'
              >
                {t(CAPABILITY_KEYS[capability])}
              </span>
            ))}
          </dd>
        </div>
        <div className='flex items-center justify-between gap-2 border-t pt-2'>
          <dt className='home-obs-muted shrink-0'>
            {t('home.observatory.fanout')}
          </dt>
          <dd className='flex items-center gap-1.5'>
            {channel.upstream.map((upstream) => (
              <span
                key={upstream}
                title={upstream}
                className='flex size-5 items-center justify-center'
              >
                {getLobeIcon(upstream, 16)}
              </span>
            ))}
          </dd>
        </div>
      </dl>
    </article>
  )
}

/** Protocol observatory: the four public endpoints and what each one relays */
export function Observatory() {
  const { t } = useTranslation()

  return (
    <section id='observatory' className='scroll-mt-24 pt-8 md:pt-11'>
      <div className={HOME_WIDE_CONTAINER}>
        <AnimateInView
          animation='fade-up'
          className='home-observatory relative overflow-hidden rounded-3xl border p-5 sm:p-8 md:p-10'
        >
          <svg
            aria-hidden='true'
            viewBox='0 0 1200 600'
            fill='none'
            preserveAspectRatio='xMidYMid slice'
            className='pointer-events-none absolute inset-0 h-full w-full'
          >
            <path
              d='M-40 420 C 260 300, 520 520, 760 300 S 1120 120, 1260 40'
              stroke='var(--obs-stream)'
              strokeWidth='1'
            />
            <path
              d='M-40 520 C 300 420, 560 620, 820 420 S 1160 260, 1260 160'
              stroke='var(--obs-stream)'
              strokeWidth='1'
              strokeDasharray='4 8'
            />
          </svg>

          <div className='relative'>
            <div className='home-obs-muted flex flex-wrap items-center justify-between gap-2 font-mono text-[10.5px] tracking-[0.14em] uppercase select-none md:text-[11px]'>
              <p className='flex items-center gap-3'>
                <span>Model Observatory</span>
                <span className='opacity-60'>/ 01</span>
              </p>
              <p className='flex items-center gap-1.5'>
                <Activity
                  className='size-3.5'
                  strokeWidth={2}
                  aria-hidden='true'
                />
                <span>Telemetry / Relay</span>
              </p>
            </div>

            <h2 className='mt-5 text-[28px] leading-[1.25] font-bold tracking-[-0.01em] text-(--obs-ink) md:mt-6 md:text-[36px]'>
              {t('home.observatory.titleLead')}
              <span className='home-obs-accent ml-[0.25em]'>
                {t('home.observatory.titleEmphasis')}
              </span>
            </h2>

            <div className='mt-4 flex flex-wrap items-center gap-3 text-[12px]'>
              <span className='inline-flex items-center gap-1.5 font-medium text-(--obs-ink)'>
                <span className='relative flex size-2'>
                  <span className='absolute inline-flex h-full w-full animate-ping rounded-full bg-emerald-400 opacity-60' />
                  <span className='relative inline-flex size-2 rounded-full bg-emerald-500' />
                </span>
                {t('home.observatory.status')}
              </span>
              <span className='home-obs-chip rounded-full border px-2.5 py-0.5 text-[11px]'>
                {t('home.observatory.sync')}
              </span>
            </div>

            <div className='mt-5 grid gap-3.5 sm:grid-cols-2 xl:grid-cols-4'>
              {OBSERVATORY_CHANNELS.map((channel) => (
                <ChannelCard key={channel.code} channel={channel} />
              ))}
            </div>

            <dl className='mt-5 grid grid-cols-2 border-t lg:grid-cols-4 lg:divide-x'>
              {OBSERVATORY_STATS.map((stat) => {
                const Icon = stat.icon
                return (
                  <div
                    key={stat.labelKey}
                    className='flex flex-col gap-1 py-4 pr-4 odd:pl-0 even:pl-4 lg:px-4 lg:first:pl-0 lg:odd:pl-4'
                  >
                    <dt className='home-obs-muted flex items-center gap-1.5 text-[12px]'>
                      <Icon
                        className='size-3.5'
                        strokeWidth={2}
                        aria-hidden='true'
                      />
                      {t(stat.labelKey)}
                    </dt>
                    <dd className='text-[26px] leading-none font-bold text-(--obs-ink) tabular-nums'>
                      {stat.value}
                    </dd>
                  </div>
                )
              })}
            </dl>

            <div className='mt-2 flex flex-wrap items-center justify-between gap-3 border-t pt-4'>
              <p className='max-w-xl text-[13px] leading-relaxed text-(--obs-ink)'>
                {t('home.observatory.summary')}
              </p>
              <Link
                to='/pricing'
                className='home-obs-action inline-flex items-center gap-1 rounded-full border px-4 py-2 text-[13px] font-medium transition-colors'
              >
                {t('home.observatory.viewModels')}
                <ArrowUpRight className='size-3.5' aria-hidden='true' />
              </Link>
            </div>

            <ul className='home-obs-muted mt-3 flex flex-wrap gap-x-5 gap-y-1.5 text-[11.5px]'>
              {OBSERVATORY_LEGEND.map((key, index) => (
                <li key={key} className='inline-flex items-center gap-1.5'>
                  <span
                    aria-hidden='true'
                    className={cn(
                      'h-0.5 w-4 rounded-full',
                      LEGEND_DOT_CLASSES[index]
                    )}
                  />
                  {t(key)}
                </li>
              ))}
            </ul>

            <p className='home-obs-muted mt-3 flex gap-1.5 text-[11.5px] leading-relaxed'>
              <Info className='mt-0.5 size-3.5 shrink-0' aria-hidden='true' />
              <span>{t('home.observatory.footnote')}</span>
            </p>
          </div>
        </AnimateInView>
      </div>
    </section>
  )
}
