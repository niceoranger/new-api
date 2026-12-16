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
import { ArrowRight, Blocks, type LucideIcon, ChartLine } from 'lucide-react'
import { Trans, useTranslation } from 'react-i18next'

import { AnimateInView } from '@/components/animate-in-view'
import { useStatus } from '@/hooks/use-status'
import { getLobeIcon } from '@/lib/lobe-icon'
import { resolveApiAddresses } from '@/lib/url'
import { cn } from '@/lib/utils'

import { HOME_CONTAINER } from '../../constants'
import { IntegrationCode } from '../integration-code'
import { SectionHeading } from '../section-heading'

interface ServiceCard {
  id: string
  titleKey: string
  subtitle: string
  descriptionKey: string
  /** Lobe brand icon, or a lucide icon drawn on a tinted disc */
  brand?: string
  icon?: LucideIcon
  iconClass?: string
}

const SERVICES: ServiceCard[] = [
  {
    id: 'openai',
    titleKey: 'home.services.openai.title',
    subtitle: 'Responses API & Chat Completions',
    descriptionKey: 'home.services.openai.desc',
    brand: 'OpenAI',
  },
  {
    id: 'claude',
    titleKey: 'home.services.claude.title',
    subtitle: 'Messages & Claude Code',
    descriptionKey: 'home.services.claude.desc',
    brand: 'Claude',
  },
  {
    id: 'tools',
    titleKey: 'home.services.tools.title',
    subtitle: 'Function Calling & MCP',
    descriptionKey: 'home.services.tools.desc',
    icon: Blocks,
    iconClass: 'bg-primary/10 text-primary',
  },
  {
    id: 'ops',
    titleKey: 'home.services.ops.title',
    subtitle: 'High availability · Low latency · Smart routing',
    descriptionKey: 'home.services.ops.desc',
    icon: ChartLine,
    iconClass:
      'bg-cyan-500/12 text-cyan-600 dark:bg-cyan-400/15 dark:text-cyan-300',
  },
]

export function Services() {
  const { t } = useTranslation()
  const { status } = useStatus()
  const { publicApiBaseUrl } = resolveApiAddresses(status)

  return (
    <section id='services' className='scroll-mt-24 pt-10 md:pt-[43px]'>
      <div className={HOME_CONTAINER}>
        <AnimateInView animation='fade-up'>
          <SectionHeading
            index='03'
            label={t('home.section.services')}
            title={t('home.services.heading')}
            description={
              <p>
                <Trans
                  i18nKey='home.services.description'
                  components={{
                    link: (
                      <Link
                        to='/pricing'
                        className='text-primary font-medium hover:underline'
                      />
                    ),
                  }}
                />
              </p>
            }
            className='mb-5 md:mb-6'
          />
        </AnimateInView>

        <div className='relative'>
          {/* Hairline rail joining the four cards on desktop */}
          <div
            aria-hidden='true'
            className='bg-border absolute top-[42px] right-8 left-8 hidden h-px lg:block'
          />
          <div className='grid gap-4 sm:grid-cols-2 lg:grid-cols-4'>
            {SERVICES.map((service, index) => {
              const Icon = service.icon
              return (
                <AnimateInView
                  key={service.id}
                  animation='fade-up'
                  delay={index * 60}
                  className='relative'
                >
                  <article className='bg-card flex h-full min-w-0 flex-col rounded-lg border p-5 pt-[21px] pb-[17px]'>
                    <div className='mb-3 flex items-start justify-between'>
                      <span
                        className={cn(
                          'flex size-[38px] items-center justify-center',
                          service.iconClass
                            ? `rounded-lg ${service.iconClass}`
                            : ''
                        )}
                      >
                        {service.brand
                          ? getLobeIcon(service.brand, 36)
                          : Icon && (
                              <Icon
                                className='size-5'
                                strokeWidth={1.8}
                                aria-hidden='true'
                              />
                            )}
                      </span>
                      <a
                        href='#integration'
                        aria-label={t('home.services.viewCode')}
                        className='text-muted-foreground hover:border-primary/50 hover:bg-accent hover:text-primary flex size-8 items-center justify-center rounded-full border transition-colors'
                      >
                        <ArrowRight className='size-3.5' aria-hidden='true' />
                      </a>
                    </div>
                    <h3 className='text-foreground text-[17px] leading-snug font-bold'>
                      {t(service.titleKey)}
                    </h3>
                    <p className='text-muted-foreground mt-1.5 text-[12px]'>
                      {service.subtitle}
                    </p>
                    <p className='text-muted-foreground mt-2.5 text-[13px] leading-relaxed'>
                      {t(service.descriptionKey)}
                    </p>
                  </article>
                </AnimateInView>
              )
            })}
          </div>
        </div>

        <div className='mt-3'>
          <IntegrationCode baseUrl={publicApiBaseUrl} />
        </div>
      </div>
    </section>
  )
}
