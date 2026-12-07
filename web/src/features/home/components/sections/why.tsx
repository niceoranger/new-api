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
import {
  CircleCheck,
  CircleX,
  type LucideIcon,
  Crown,
  TriangleAlert,
  Workflow,
} from 'lucide-react'
import { Trans, useTranslation } from 'react-i18next'

import { AnimateInView } from '@/components/animate-in-view'
import { cn } from '@/lib/utils'

import { HOME_CONTAINER } from '../../constants'
import { SectionHeading } from '../section-heading'

interface WhyItem {
  leadKey: string
  restKey: string
}

interface WhyColumn {
  numeral: string
  titleKey: string
  washClass: string
  icon: LucideIcon
  iconClass: string
  itemIcon: LucideIcon
  itemIconClass: string
  items: WhyItem[]
}

// Mirrors the reference layout: what a gateway gets right, what the
// alternative costs, and why this deployment — each with a watermark numeral
const WHY_COLUMNS: WhyColumn[] = [
  {
    numeral: '01',
    titleKey: 'home.why.unified.title',
    washClass: 'home-wash-mint',
    icon: Workflow,
    iconClass:
      'bg-emerald-500/12 text-emerald-600 dark:bg-emerald-400/15 dark:text-emerald-300',
    itemIcon: CircleCheck,
    itemIconClass: 'text-emerald-600 dark:text-emerald-300',
    items: [
      {
        leadKey: 'home.why.unified.1.lead',
        restKey: 'home.why.unified.1.rest',
      },
      {
        leadKey: 'home.why.unified.2.lead',
        restKey: 'home.why.unified.2.rest',
      },
      {
        leadKey: 'home.why.unified.3.lead',
        restKey: 'home.why.unified.3.rest',
      },
      {
        leadKey: 'home.why.unified.4.lead',
        restKey: 'home.why.unified.4.rest',
      },
    ],
  },
  {
    numeral: '02',
    titleKey: 'home.why.fragmented.title',
    washClass: '',
    icon: TriangleAlert,
    iconClass:
      'bg-rose-500/10 text-rose-500 dark:bg-rose-400/15 dark:text-rose-300',
    itemIcon: CircleX,
    itemIconClass: 'text-rose-500 dark:text-rose-300',
    items: [
      {
        leadKey: 'home.why.fragmented.1.lead',
        restKey: 'home.why.fragmented.1.rest',
      },
      {
        leadKey: 'home.why.fragmented.2.lead',
        restKey: 'home.why.fragmented.2.rest',
      },
      {
        leadKey: 'home.why.fragmented.3.lead',
        restKey: 'home.why.fragmented.3.rest',
      },
      {
        leadKey: 'home.why.fragmented.4.lead',
        restKey: 'home.why.fragmented.4.rest',
      },
    ],
  },
  {
    numeral: '03',
    titleKey: 'home.why.choice.title',
    washClass: 'home-wash-blue',
    icon: Crown,
    iconClass: 'bg-primary/10 text-primary',
    itemIcon: CircleCheck,
    itemIconClass: 'text-primary',
    items: [
      { leadKey: 'home.why.choice.1.lead', restKey: 'home.why.choice.1.rest' },
      { leadKey: 'home.why.choice.2.lead', restKey: 'home.why.choice.2.rest' },
      { leadKey: 'home.why.choice.3.lead', restKey: 'home.why.choice.3.rest' },
      { leadKey: 'home.why.choice.4.lead', restKey: 'home.why.choice.4.rest' },
    ],
  },
]

interface WhyProps {
  systemName: string
}

export function Why(props: WhyProps) {
  const { t } = useTranslation()

  return (
    <section id='advantages' className='scroll-mt-24 pt-10 md:pt-[43px]'>
      <div className={HOME_CONTAINER}>
        <AnimateInView animation='fade-up'>
          <SectionHeading
            index='02'
            label={t('home.section.why')}
            title={
              <>
                {t('home.why.titleLead')}
                <span className='text-foreground decoration-primary/35 ml-[0.25em] underline underline-offset-[6px]'>
                  {t('home.why.titleName')}
                </span>
              </>
            }
            description={
              <>
                <p>
                  <Trans
                    i18nKey='home.why.intro1'
                    components={{
                      strong: (
                        <strong className='text-foreground font-semibold' />
                      ),
                    }}
                  />
                </p>
                <p className='mt-1'>
                  <Trans
                    i18nKey='home.why.intro2'
                    components={{
                      strong: (
                        <strong className='text-foreground font-semibold' />
                      ),
                    }}
                  />
                </p>
              </>
            }
            className='mb-5 md:mb-6'
          />
        </AnimateInView>

        <div className='grid gap-4 md:grid-cols-3 lg:gap-[18px]'>
          {WHY_COLUMNS.map((column, index) => {
            const Icon = column.icon
            const ItemIcon = column.itemIcon
            return (
              <AnimateInView
                key={column.numeral}
                animation='fade-up'
                delay={index * 70}
                className={cn(
                  'bg-card relative overflow-hidden rounded-lg border p-5 pt-[21px] pb-[23px]',
                  column.washClass
                )}
              >
                <span
                  aria-hidden='true'
                  className='text-foreground/[0.06] pointer-events-none absolute top-3 right-5 text-[64px] leading-none font-bold select-none'
                >
                  {column.numeral}
                </span>

                <div
                  className={cn(
                    'flex size-[50px] items-center justify-center rounded-full',
                    column.iconClass
                  )}
                >
                  <Icon
                    className='size-[26px]'
                    strokeWidth={2}
                    aria-hidden='true'
                  />
                </div>

                <h3 className='text-foreground mt-5 text-[18px] font-bold tracking-tight'>
                  {t(column.titleKey, { name: props.systemName })}
                </h3>

                <ul className='mt-4 space-y-3.5'>
                  {column.items.map((item) => (
                    <li
                      key={item.leadKey}
                      className='text-muted-foreground flex items-start gap-2.5 text-[13.5px] leading-relaxed'
                    >
                      <ItemIcon
                        className={cn(
                          'mt-0.5 size-4 shrink-0',
                          column.itemIconClass
                        )}
                        aria-hidden='true'
                      />
                      <span>
                        <strong className='text-foreground font-semibold'>
                          {t(item.leadKey)}
                        </strong>
                        {t(item.restKey)}
                      </span>
                    </li>
                  ))}
                </ul>
              </AnimateInView>
            )
          })}
        </div>
      </div>
    </section>
  )
}
