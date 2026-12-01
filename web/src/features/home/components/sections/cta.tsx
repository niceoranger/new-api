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
import { ArrowRight } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { AnimateInView } from '@/components/animate-in-view'
import { Button } from '@/components/ui/button'

interface CTAProps {
  className?: string
  isAuthenticated?: boolean
}

export function CTA(props: CTAProps) {
  const { t } = useTranslation()

  if (props.isAuthenticated) {
    return null
  }

  return (
    <section className='bg-background relative z-10 pb-16 md:pb-20'>
      <AnimateInView
        className='mx-auto max-w-[1180px] px-6'
        animation='fade-up'
      >
        <div className='jiji-closing-banner flex flex-col items-start justify-between gap-6 rounded-xl px-7 py-10 md:flex-row md:items-center md:px-10 md:py-12'>
          <div className='max-w-xl'>
            <div className='text-primary mb-2 font-mono text-[11px] font-semibold tracking-[0.16em] uppercase'>
              READY TO BUILD?
            </div>
            <h2 className='text-foreground text-2xl leading-[1.25] font-bold tracking-[-0.02em] md:text-3xl'>
              <span className='block'>{t('Ready to simplify')}</span>
              <span className='jiji-crystal-text block'>
                {t('your AI integration?')}
              </span>
            </h2>
            <p className='text-muted-foreground mt-2.5 text-[14.5px] leading-relaxed'>
              {t('home.cta.subtitle')}
            </p>
          </div>

          <div className='flex shrink-0 flex-wrap items-center gap-3'>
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
              className='border-border bg-card text-foreground hover:border-primary/60 hover:bg-accent hover:text-primary h-11 rounded-[10px] px-5 text-sm font-medium'
              render={<Link to='/pricing' />}
            >
              {t('View Pricing')}
            </Button>
          </div>
        </div>
      </AnimateInView>
    </section>
  )
}
