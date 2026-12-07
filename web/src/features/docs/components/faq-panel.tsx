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
import { CircleHelp, Plus, Search } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from '@/components/ui/accordion'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { cn } from '@/lib/utils'

import { FAQ_CATEGORIES, getFaqItems, type FaqCategory } from '../content'

const CATEGORY_LABELS: Record<FaqCategory, string> = {
  all: 'docs.category.all',
  config: 'docs.category.config',
  billing: 'docs.category.billing',
  quality: 'docs.category.quality',
  support: 'docs.category.support',
}

export function FaqPanel() {
  const { t, i18n } = useTranslation()
  const lang = i18n.resolvedLanguage || i18n.language
  const [query, setQuery] = useState('')
  const [category, setCategory] = useState<FaqCategory>('all')

  const items = useMemo(() => {
    const needle = query.trim().toLowerCase()
    return getFaqItems(lang).filter((item) => {
      if (category !== 'all' && item.category !== category) return false
      if (!needle) return true
      return (
        item.q.toLowerCase().includes(needle) ||
        item.a.toLowerCase().includes(needle)
      )
    })
  }, [query, category, lang])

  return (
    <div className='space-y-5'>
      <div className='space-y-3'>
        <div className='relative max-w-md'>
          <Search
            className='text-muted-foreground pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2'
            aria-hidden='true'
          />
          <Input
            value={query}
            onChange={(event) => setQuery(event.target.value)}
            placeholder={t('docs.faq.searchPlaceholder')}
            aria-label={t('docs.faq.searchPlaceholder')}
            className='pl-9'
          />
        </div>
        <div className='flex flex-wrap items-center gap-2'>
          {FAQ_CATEGORIES.map((key) => {
            const active = category === key
            return (
              <Button
                key={key}
                type='button'
                size='sm'
                variant={active ? 'default' : 'ghost'}
                aria-pressed={active}
                onClick={() => setCategory(key)}
                className={cn(
                  'h-7 rounded-full px-3 text-xs font-medium',
                  !active && 'bg-muted text-muted-foreground hover:bg-muted/70'
                )}
              >
                {t(CATEGORY_LABELS[key])}
              </Button>
            )
          })}
        </div>
      </div>

      {items.length > 0 ? (
        <>
          <p className='text-muted-foreground/70 text-xs'>
            {t('docs.faq.resultCount', { count: items.length })}
          </p>
          <Accordion multiple className='gap-3'>
            {items.map((item) => (
              <AccordionItem
                key={item.id}
                value={item.id}
                className='bg-card rounded-xl border px-5'
              >
                <AccordionTrigger className='text-foreground items-center gap-3 py-4 text-sm font-semibold hover:no-underline **:data-[slot=accordion-trigger-icon]:hidden'>
                  <span>{item.q}</span>
                  <Plus
                    className='text-muted-foreground group-aria-expanded/accordion-trigger:text-primary size-4 shrink-0 transition-transform duration-200 group-aria-expanded/accordion-trigger:rotate-45'
                    aria-hidden='true'
                  />
                </AccordionTrigger>
                <AccordionContent className='text-foreground'>
                  <p className='text-muted-foreground pr-6 pb-1 text-[13.5px] leading-[1.85]'>
                    {item.a}
                  </p>
                </AccordionContent>
              </AccordionItem>
            ))}
          </Accordion>
        </>
      ) : (
        <div className='flex flex-col items-center justify-center py-14 text-center'>
          <div className='bg-muted mb-3 flex size-12 items-center justify-center rounded-full'>
            <CircleHelp
              className='text-muted-foreground size-6'
              aria-hidden='true'
            />
          </div>
          <p className='text-muted-foreground text-sm'>
            {t('docs.faq.noResult')}
          </p>
        </div>
      )}
    </div>
  )
}
