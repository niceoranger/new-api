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
import { Trans, useTranslation } from 'react-i18next'

import { AnimateInView } from '@/components/animate-in-view'
import { Button } from '@/components/ui/button'

import { HOME_WIDE_CONTAINER } from '../../constants'

interface ClosingProps {
  isAuthenticated?: boolean
  systemName: string
  logo: string
}

export function Closing(props: ClosingProps) {
  const { t } = useTranslation()
  const primaryTo = props.isAuthenticated ? '/dashboard' : '/sign-up'

  return (
    <section className='pt-10 pb-10 md:pt-[26px] md:pb-8'>
      <div className={HOME_WIDE_CONTAINER}>
        <AnimateInView
          animation='fade-up'
          className='home-closing-banner relative flex flex-col items-start gap-5 overflow-hidden rounded-lg border py-6 pr-6 pl-6 sm:pr-[30%] md:min-h-[178px] md:flex-row md:items-center md:gap-6 md:py-7 md:pr-[20%] md:pl-12'
        >
          <svg
            aria-hidden='true'
            viewBox='0 0 1200 180'
            fill='none'
            preserveAspectRatio='xMidYMid slice'
            className='pointer-events-none absolute inset-0 h-full w-full'
          >
            <path
              d='M760 200 C 860 120, 940 60, 1120 -20'
              stroke='var(--border)'
              strokeWidth='1'
            />
            <path
              d='M820 220 C 920 140, 1000 80, 1200 0'
              stroke='var(--border)'
              strokeWidth='0.9'
              strokeDasharray='5 7'
            />
          </svg>

          <div className='relative min-w-0 flex-1'>
            <p className='text-primary mb-1 text-[12px] font-medium'>
              {t('home.closing.eyebrow')}
            </p>
            <h2 className='text-foreground text-[22px] leading-[1.3] font-bold tracking-[-0.01em] md:text-[26px]'>
              <Trans
                i18nKey='home.closing.title'
                values={{ name: props.systemName }}
                components={{
                  name: <span className='text-primary' />,
                }}
              />
            </h2>
            <p className='text-muted-foreground mt-1.5 text-[13.5px]'>
              {t('home.closing.subtitle')}
            </p>
          </div>

          <Button
            className='group home-pill-button h-[42px] shrink-0 rounded-full px-5 text-[14px] font-medium'
            render={<Link to={primaryTo} />}
          >
            {t('home.closing.cta')}
            <ArrowRight
              className='transition-transform duration-200 group-hover:translate-x-0.5'
              aria-hidden='true'
            />
          </Button>

          <img
            src={props.logo}
            alt=''
            aria-hidden='true'
            className='home-closing-logo pointer-events-none absolute right-[5%] bottom-3 hidden size-[104px] object-contain md:block'
          />
        </AnimateInView>
      </div>
    </section>
  )
}
