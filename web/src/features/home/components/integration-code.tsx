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
import { useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from '@/components/ui/accordion'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'

import { INTEGRATION_EXAMPLES, type IntegrationExample } from '../constants'

type ExampleId = IntegrationExample['id']

const PANEL_ID = 'integration'
const PANEL_HASH = `#${PANEL_ID}`

/**
 * Collapsible quick-start snippets (Python / Node.js / cURL) with a copy
 * button. Stays collapsed in the normal flow and expands itself whenever the
 * URL targets `#integration`, so in-page links can deep-link to the samples.
 */
export function IntegrationCode(props: { baseUrl?: string }) {
  const { t } = useTranslation()
  const baseUrl = props.baseUrl || window.location.origin
  const [open, setOpen] = useState(false)
  const [exampleId, setExampleId] = useState<ExampleId>('python')

  useEffect(() => {
    const syncWithHash = () => {
      if (window.location.hash === PANEL_HASH) setOpen(true)
    }
    const handleAnchorClick = (event: MouseEvent) => {
      const target = event.target as HTMLElement | null
      const anchor = target?.closest('a[href="#integration"]')
      if (anchor) setOpen(true)
    }
    syncWithHash()
    window.addEventListener('hashchange', syncWithHash)
    document.addEventListener('click', handleAnchorClick)
    return () => {
      window.removeEventListener('hashchange', syncWithHash)
      document.removeEventListener('click', handleAnchorClick)
    }
  }, [])

  const example =
    INTEGRATION_EXAMPLES.find((item) => item.id === exampleId) ??
    INTEGRATION_EXAMPLES[0]
  const code = example.code(baseUrl)

  return (
    <Accordion
      id={PANEL_ID}
      className='scroll-mt-24'
      value={open ? [PANEL_ID] : []}
      onValueChange={(value) => setOpen(value.includes(PANEL_ID))}
    >
      <AccordionItem
        value={PANEL_ID}
        className='border-none'
        data-testid='home-integration'
      >
        <AccordionTrigger className='text-muted-foreground hover:text-foreground **:data-[slot=accordion-trigger-icon]:text-muted-foreground w-full justify-start gap-3 py-2 text-[12px] font-medium hover:no-underline **:data-[slot=accordion-trigger-icon]:ml-0 **:data-[slot=accordion-trigger-icon]:size-3.5'>
          <span>{t('home.code.summary')}</span>
          <span className='text-[11px] font-normal'>
            Python · Node.js · cURL
          </span>
        </AccordionTrigger>
        <AccordionContent className='text-foreground'>
          <div className='bg-card overflow-hidden rounded-lg border'>
            <Tabs
              value={exampleId}
              onValueChange={(value) => setExampleId(value as ExampleId)}
              className='gap-0'
            >
              <div className='flex min-h-12 items-center justify-between gap-3 border-b px-4'>
                <TabsList variant='line'>
                  {INTEGRATION_EXAMPLES.map((item) => (
                    <TabsTrigger
                      key={item.id}
                      value={item.id}
                      className='text-[13px] font-normal data-active:font-medium'
                    >
                      {item.label}
                    </TabsTrigger>
                  ))}
                </TabsList>
                <CopyButton
                  value={code}
                  variant='ghost'
                  size='sm'
                  className='text-muted-foreground -mr-2'
                >
                  {t('Copy')}
                </CopyButton>
              </div>
              {INTEGRATION_EXAMPLES.map((item) => (
                <TabsContent
                  key={item.id}
                  value={item.id}
                  className='outline-none'
                >
                  <pre className='home-code-block'>
                    <code>{item.code(baseUrl)}</code>
                  </pre>
                </TabsContent>
              ))}
              <div className='home-code-status'>
                <span className='size-1.5 shrink-0 rounded-full bg-emerald-400' />
                <span>{t('home.code.status')}</span>
                <span className='ml-auto'>{t('home.code.statusHint')}</span>
              </div>
            </Tabs>
          </div>
        </AccordionContent>
      </AccordionItem>
    </Accordion>
  )
}
