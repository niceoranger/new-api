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
import { ArrowRight, Plus } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { AnimateInView } from '@/components/animate-in-view'
import { useStatus } from '@/hooks/use-status'

interface FaqItem {
  id: string
  question: string
  answer: string
  linkType?: 'pricing' | 'docs'
}

export function FAQ() {
  const { t } = useTranslation()
  const { status } = useStatus()
  const docsUrl =
    (status?.docs_link as string | undefined) || 'https://docs.newapi.pro'
  const isExternalDocs = docsUrl.startsWith('http')

  const items: FaqItem[] = [
    {
      id: 'protocols',
      question: t('home.faq.q1'),
      answer: t('home.faq.a1'),
    },
    {
      id: 'clients',
      question: t('home.faq.q2'),
      answer: t('home.faq.a2'),
      linkType: 'docs',
    },
    {
      id: 'providers',
      question: t('home.faq.q3'),
      answer: t('home.faq.a3'),
    },
    {
      id: 'billing',
      question: t('home.faq.q4'),
      answer: t('home.faq.a4'),
      linkType: 'pricing',
    },
    {
      id: 'failover',
      question: t('home.faq.q5'),
      answer: t('home.faq.a5'),
    },
    {
      id: 'security',
      question: t('home.faq.q6'),
      answer: t('home.faq.a6'),
    },
  ]

  const renderInlineLink = (linkType: 'pricing' | 'docs' | undefined) => {
    if (!linkType) return null
    if (linkType === 'pricing') {
      return (
        <Link
          to='/pricing'
          className='text-primary mt-3 inline-flex items-center gap-1 text-[13px] font-medium hover:underline'
        >
          <span>{t('home.faq.viewPricing')}</span>
          <ArrowRight className='size-3.5' aria-hidden='true' />
        </Link>
      )
    }
    if (isExternalDocs) {
      return (
        <a
          href={docsUrl}
          target='_blank'
          rel='noopener noreferrer'
          className='text-primary mt-3 inline-flex items-center gap-1 text-[13px] font-medium hover:underline'
        >
          <span>{t('home.faq.viewDocs')}</span>
          <ArrowRight className='size-3.5' aria-hidden='true' />
        </a>
      )
    }
    return (
      <Link
        to={docsUrl}
        className='text-primary mt-3 inline-flex items-center gap-1 text-[13px] font-medium hover:underline'
      >
        <span>{t('home.faq.viewDocs')}</span>
        <ArrowRight className='size-3.5' aria-hidden='true' />
      </Link>
    )
  }

  return (
    <section
      id='faq'
      className='bg-background relative z-10 scroll-mt-24 py-20 md:py-24'
    >
      <div className='mx-auto max-w-[1180px] px-6'>
        <AnimateInView className='mb-8 flex flex-col justify-between gap-4 sm:flex-row sm:items-end'>
          <div>
            <div className='text-muted-foreground mb-2.5 flex items-center gap-2 font-mono text-[11px] font-medium tracking-[0.14em] uppercase'>
              <span className='text-primary font-semibold'>05</span>
              <span className='text-border' aria-hidden='true'>
                |
              </span>
              <span>FAQ</span>
            </div>
            <h2 className='text-foreground text-[28px] leading-tight font-bold tracking-[-0.02em] md:text-[34px]'>
              {t('home.faq.title')}
            </h2>
            <p className='text-muted-foreground mt-2.5 text-[14.5px] leading-relaxed'>
              {t('home.faq.subtitle')}
            </p>
          </div>

          {isExternalDocs ? (
            <a
              href={docsUrl}
              target='_blank'
              rel='noopener noreferrer'
              className='text-primary inline-flex shrink-0 items-center gap-1 text-sm font-medium transition-opacity hover:opacity-80'
            >
              <span>{t('Docs')}</span>
              <ArrowRight className='size-4' aria-hidden='true' />
            </a>
          ) : (
            <Link
              to={docsUrl}
              className='text-primary inline-flex shrink-0 items-center gap-1 text-sm font-medium transition-opacity hover:opacity-80'
            >
              <span>{t('Docs')}</span>
              <ArrowRight className='size-4' aria-hidden='true' />
            </Link>
          )}
        </AnimateInView>

        {/* Two independent vertical columns so opening a card never creates cross-column gaps */}
        <AnimateInView
          animation='fade-up'
          className='grid grid-cols-1 gap-3.5 md:grid-cols-2'
        >
          <div className='flex flex-col gap-2.5'>
            {items
              .filter((_item, idx) => idx % 2 === 0)
              .map((item) => (
                <details key={item.id} className='jiji-faq-item'>
                  <summary className='jiji-faq-summary text-foreground flex cursor-pointer list-none items-center justify-between gap-4 px-5 py-4 text-[14.5px] font-medium select-none'>
                    <span>{item.question}</span>
                    <Plus
                      className='jiji-faq-plus text-muted-foreground size-4 shrink-0 transition-transform duration-200'
                      aria-hidden='true'
                    />
                  </summary>
                  <div className='text-muted-foreground px-5 pb-5 text-[13.5px] leading-[1.85]'>
                    <p>{item.answer}</p>
                    {renderInlineLink(item.linkType)}
                  </div>
                </details>
              ))}
          </div>
          <div className='flex flex-col gap-2.5'>
            {items
              .filter((_item, idx) => idx % 2 === 1)
              .map((item) => (
                <details key={item.id} className='jiji-faq-item'>
                  <summary className='jiji-faq-summary text-foreground flex cursor-pointer list-none items-center justify-between gap-4 px-5 py-4 text-[14.5px] font-medium select-none'>
                    <span>{item.question}</span>
                    <Plus
                      className='jiji-faq-plus text-muted-foreground size-4 shrink-0 transition-transform duration-200'
                      aria-hidden='true'
                    />
                  </summary>
                  <div className='text-muted-foreground px-5 pb-5 text-[13.5px] leading-[1.85]'>
                    <p>{item.answer}</p>
                    {renderInlineLink(item.linkType)}
                  </div>
                </details>
              ))}
          </div>
        </AnimateInView>
      </div>
    </section>
  )
}
