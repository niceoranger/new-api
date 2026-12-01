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
import { useRef, useEffect, useCallback } from 'react'
import { useTranslation } from 'react-i18next'

import { AnimateInView } from '@/components/animate-in-view'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { getLobeIcon } from '@/lib/lobe-icon'

const ECOSYSTEM_PROVIDERS = [
  { name: 'OpenAI', icon: 'OpenAI' },
  { name: 'Claude', icon: 'Claude.Color' },
  { name: 'Anthropic', icon: 'Anthropic' },
  { name: 'Gemini', icon: 'Gemini.Color' },
  { name: 'DeepSeek', icon: 'DeepSeek.Color' },
  { name: 'Qwen', icon: 'Qwen.Color' },
  { name: 'Meta', icon: 'Meta.Color' },
  { name: 'Mistral', icon: 'Mistral.Color' },
  { name: 'xAI', icon: 'Grok' },
] as const

interface CounterProps {
  end: number
  suffix?: string
  prefix?: string
  duration?: number
  decimals?: number
  locale?: string
}

function Counter(props: CounterProps) {
  const ref = useRef<HTMLSpanElement>(null)
  const startedRef = useRef(false)
  const end = props.end
  const suffix = props.suffix ?? ''
  const prefix = props.prefix ?? ''
  const duration = props.duration ?? 1600
  const decimals = props.decimals ?? 0
  const locale = props.locale

  const formatValue = useCallback(
    (v: number) =>
      decimals > 0 ? v.toFixed(decimals) : formatNumber(Math.round(v), locale),
    [decimals, locale]
  )

  const animate = useCallback(() => {
    const el = ref.current
    if (!el) return
    const start = performance.now()
    const step = (now: number) => {
      const progress = Math.min((now - start) / duration, 1)
      const eased = 1 - Math.pow(1 - progress, 3)
      el.textContent = `${prefix}${formatValue(eased * end)}${suffix}`
      if (progress < 1) requestAnimationFrame(step)
    }
    requestAnimationFrame(step)
  }, [end, duration, prefix, suffix, formatValue])

  useEffect(() => {
    const el = ref.current
    if (!el) return

    const mq = window.matchMedia('(prefers-reduced-motion: reduce)')
    if (mq.matches) {
      el.textContent = `${prefix}${formatValue(end)}${suffix}`
      return
    }

    const observer = new IntersectionObserver(
      ([entry]) => {
        if (entry.isIntersecting && !startedRef.current) {
          startedRef.current = true
          animate()
          observer.unobserve(el)
        }
      },
      { threshold: 0.4 }
    )

    observer.observe(el)
    return () => observer.disconnect()
  }, [animate, end, prefix, suffix, formatValue])

  return (
    <span ref={ref} className='tabular-nums'>
      {prefix}0{suffix}
    </span>
  )
}

interface StatsProps {
  className?: string
}

interface StatItem {
  end: number
  suffix: string
  label: string
  decimals?: number
}

export function Stats(_props: StatsProps) {
  const { i18n, t } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)

  const stats: StatItem[] = [
    { end: 50, suffix: '+', label: t('upstream services integrated') },
    { end: 100, suffix: '+', label: t('model billing support') },
    { end: 50, suffix: '+', label: t('compatible API routes') },
    { end: 10, suffix: '+', label: t('scheduling controls') },
  ]

  return (
    <div className='relative z-10'>
      {/* 4-column hero stat strip with crisp vertical hairline dividers */}
      <div className='border-border bg-card/80 border-t'>
        <AnimateInView
          animation='fade-up'
          className='mx-auto max-w-[1180px] px-6 py-7'
        >
          <div className='divide-border grid grid-cols-2 gap-y-5 md:grid-cols-4 md:divide-x'>
            {stats.map((s) => (
              <div
                key={s.label}
                className='flex flex-col items-center px-4 text-center'
              >
                <span className='text-foreground font-mono text-2xl font-bold tracking-tight md:text-[28px]'>
                  <Counter
                    end={s.end}
                    suffix={s.suffix}
                    decimals={s.decimals}
                    locale={locale}
                  />
                </span>
                <span className='text-muted-foreground mt-1 text-xs'>
                  {s.label}
                </span>
              </div>
            ))}
          </div>
        </AnimateInView>
      </div>

      {/* Model Ecosystem Strip bounded by hairline borders (jiji.cc style) */}
      <div className='border-border bg-card border-y'>
        <div className='mx-auto flex max-w-[1180px] flex-wrap items-center justify-center gap-x-8 gap-y-3 px-6 py-4 md:justify-between'>
          {ECOSYSTEM_PROVIDERS.map((provider) => (
            <div
              key={provider.name}
              className='text-muted-foreground hover:text-foreground inline-flex items-center gap-2 text-xs font-semibold tracking-wide transition-colors'
            >
              <span className='flex size-5 shrink-0 items-center justify-center'>
                {getLobeIcon(provider.icon, 18)}
              </span>
              <span>{provider.name}</span>
            </div>
          ))}
        </div>
      </div>
    </div>
  )
}
