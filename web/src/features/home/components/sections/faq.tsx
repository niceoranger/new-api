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
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from '@/components/ui/accordion'
import { useStatus } from '@/hooks/use-status'
import { useSystemConfig } from '@/hooks/use-system-config'

import { DEFAULT_DOCS_URL, HOME_CONTAINER } from '../../constants'
import { SectionHeading } from '../section-heading'

type FaqLinkTarget = 'pricing' | 'integration' | 'docs'

interface FaqLink {
  target: FaqLinkTarget
  labelKey: string
}

interface FaqItem {
  id: string
  questionKey: string
  answerKey: string
  link?: FaqLink
}

// Same six questions as the reference FAQ, ordered left/right by column
const FAQ_ITEMS: FaqItem[] = [
  { id: 'what', questionKey: 'home.faq.q1', answerKey: 'home.faq.a1' },
  {
    id: 'reasoning',
    questionKey: 'home.faq.q2',
    answerKey: 'home.faq.a2',
  },
  {
    id: 'models',
    questionKey: 'home.faq.q3',
    answerKey: 'home.faq.a3',
    link: { target: 'pricing', labelKey: 'home.faq.viewModels' },
  },
  { id: 'judge', questionKey: 'home.faq.q4', answerKey: 'home.faq.a4' },
  {
    id: 'connect',
    questionKey: 'home.faq.q5',
    answerKey: 'home.faq.a5',
    link: { target: 'integration', labelKey: 'home.faq.viewExamples' },
  },
  {
    id: 'plan',
    questionKey: 'home.faq.q6',
    answerKey: 'home.faq.a6',
    link: { target: 'pricing', labelKey: 'home.faq.viewPlans' },
  },
]

const FAQ_TRIGGER_CLASSNAME =
  'text-foreground hover:no-underline relative flex w-full cursor-pointer items-center justify-between gap-4 rounded-xl py-4 pr-4 pl-5 text-[14.5px] font-normal hover:bg-muted/40 **:data-[slot=accordion-trigger-icon]:hidden'

function FaqAnswerLink(props: { link: FaqLink; docsUrl: string }) {
  const { t } = useTranslation()
  const label = t(props.link.labelKey)
  const className =
    'text-primary mt-3 inline-flex items-center gap-1 text-[13px] font-medium hover:underline'
  const arrow = <ArrowRight className='size-3.5' aria-hidden='true' />

  if (props.link.target === 'integration') {
    return (
      <a href='#integration' className={className}>
        <span>{label}</span>
        {arrow}
      </a>
    )
  }

  if (props.link.target === 'docs' && props.docsUrl.startsWith('http')) {
    return (
      <a
        href={props.docsUrl}
        target='_blank'
        rel='noopener noreferrer'
        className={className}
      >
        <span>{label}</span>
        {arrow}
      </a>
    )
  }

  const to = props.link.target === 'pricing' ? '/pricing' : props.docsUrl
  return (
    <Link to={to} className={className}>
      <span>{label}</span>
      {arrow}
    </Link>
  )
}

function FaqColumn(props: {
  items: FaqItem[]
  docsUrl: string
  values: { name: string; baseUrl: string }
}) {
  const { t } = useTranslation()

  return (
    <Accordion multiple className='gap-2.5'>
      {props.items.map((item) => (
        <AccordionItem
          key={item.id}
          value={item.id}
          className='home-faq-item rounded-xl border'
        >
          <AccordionTrigger className={FAQ_TRIGGER_CLASSNAME}>
            <span>{t(item.questionKey, props.values)}</span>
            <Plus
              className='text-muted-foreground group-aria-expanded/accordion-trigger:text-primary size-4 shrink-0 transition-transform duration-200 group-aria-expanded/accordion-trigger:rotate-45'
              aria-hidden='true'
            />
          </AccordionTrigger>
          <AccordionContent className='text-foreground'>
            <div className='text-muted-foreground px-5 pb-5 text-[13.5px] leading-[1.85]'>
              <p>{t(item.answerKey, props.values)}</p>
              {item.link && (
                <FaqAnswerLink link={item.link} docsUrl={props.docsUrl} />
              )}
            </div>
          </AccordionContent>
        </AccordionItem>
      ))}
    </Accordion>
  )
}

export function FAQ() {
  const { t } = useTranslation()
  const { status } = useStatus()
  const { systemName } = useSystemConfig()
  const docsUrl = (status?.docs_link as string | undefined) || DEFAULT_DOCS_URL
  // Questions and answers name the deployment; answers show its own base URL
  const values = { name: systemName, baseUrl: window.location.origin }
  const isExternalDocs = docsUrl.startsWith('http')
  const supportLinkClassName =
    'text-primary inline-flex shrink-0 items-center gap-1 text-[13px] font-medium transition-opacity hover:opacity-80'

  return (
    <section id='faq' className='scroll-mt-24 pt-10 pb-2 md:pt-12'>
      <div className={HOME_CONTAINER}>
        <AnimateInView animation='fade-up'>
          <SectionHeading
            index='05'
            label='FAQ'
            title={t('home.faq.title')}
            description={<p>{t('home.faq.subtitle')}</p>}
            className='mb-4'
            aside={
              isExternalDocs ? (
                <a
                  href={docsUrl}
                  target='_blank'
                  rel='noopener noreferrer'
                  className={supportLinkClassName}
                >
                  <span>{t('home.faq.support')}</span>
                  <ArrowRight className='size-4' aria-hidden='true' />
                </a>
              ) : (
                <Link to={docsUrl} className={supportLinkClassName}>
                  <span>{t('home.faq.support')}</span>
                  <ArrowRight className='size-4' aria-hidden='true' />
                </Link>
              )
            }
          />
        </AnimateInView>

        {/* Two independent columns so opening a card never creates cross-column gaps */}
        <AnimateInView
          animation='fade-up'
          className='grid gap-3.5 md:grid-cols-2'
        >
          <FaqColumn
            docsUrl={docsUrl}
            values={values}
            items={FAQ_ITEMS.filter((_item, index) => index % 2 === 0)}
          />
          <FaqColumn
            docsUrl={docsUrl}
            values={values}
            items={FAQ_ITEMS.filter((_item, index) => index % 2 === 1)}
          />
        </AnimateInView>
      </div>
    </section>
  )
}
