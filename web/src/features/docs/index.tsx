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
import { BookOpen } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { PublicLayout } from '@/components/layout'
import { Tabs, TabsContent, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { usePricingData } from '@/features/pricing/hooks'
import { useStatus } from '@/hooks/use-status'
import { useSystemConfig } from '@/hooks/use-system-config'

import { FaqPanel } from './components/faq-panel'
import { GuidePanel } from './components/guide-panel'
import { buildGuides } from './content'

const MODEL_PLACEHOLDER = 'YOUR_MODEL_ID'
/** How many published models the example picker offers */
const MODEL_OPTION_LIMIT = 40

type DocTab = 'guide' | 'faq'

export function Docs() {
  const { t, i18n } = useTranslation()
  const lang = i18n.resolvedLanguage || i18n.language
  const { status } = useStatus()
  const { systemName } = useSystemConfig()
  const { models } = usePricingData()
  const [tab, setTab] = useState<DocTab>('guide')
  const [activeGuide, setActiveGuide] = useState('claude-code')
  const [selectedModel, setSelectedModel] = useState('')

  const modelOptions = useMemo(() => {
    const names = models
      .map((model) => model.model_name?.trim())
      .filter((name): name is string => Boolean(name))
    return [...new Set(names)].slice(0, MODEL_OPTION_LIMIT)
  }, [models])

  // Fall back to the first published model so samples are never empty
  const model = selectedModel || modelOptions[0] || MODEL_PLACEHOLDER
  const base =
    typeof status?.server_address === 'string' &&
    status.server_address.trim() !== ''
      ? status.server_address.trim().replace(/\/+$/, '')
      : window.location.origin

  const guides = useMemo(
    () => buildGuides({ base, model, site: systemName, locale: lang }),
    [base, model, systemName, lang]
  )

  return (
    <PublicLayout>
      <div className='mx-auto w-full max-w-5xl space-y-6 px-1 py-4'>
        <header className='space-y-2'>
          <h1 className='text-foreground flex items-center gap-2 text-2xl font-bold tracking-tight'>
            <BookOpen className='text-primary size-6' aria-hidden='true' />
            {t('docs.title')}
          </h1>
          <p className='text-muted-foreground text-sm'>{t('docs.subtitle')}</p>
          <p className='text-muted-foreground font-mono text-xs'>
            {t('docs.baseUrl')}: {base}
          </p>
        </header>

        <Tabs
          value={tab}
          onValueChange={(value) => setTab(value as DocTab)}
          className='gap-4'
        >
          <TabsList variant='line' className='h-auto'>
            <TabsTrigger value='guide' className='px-3 py-2.5 text-sm'>
              {t('docs.tab.guide')}
            </TabsTrigger>
            <TabsTrigger value='faq' className='px-3 py-2.5 text-sm'>
              {t('docs.tab.faq')}
            </TabsTrigger>
          </TabsList>

          <TabsContent
            value='guide'
            className='bg-card rounded-xl border p-5 sm:p-6'
          >
            <GuidePanel
              guides={guides}
              activeKey={activeGuide}
              onSelect={setActiveGuide}
              model={model}
              onModelChange={setSelectedModel}
              modelOptions={modelOptions}
              baseUrl={base}
            />
          </TabsContent>

          <TabsContent
            value='faq'
            className='bg-card rounded-xl border p-5 sm:p-6'
          >
            <FaqPanel />
          </TabsContent>
        </Tabs>
      </div>
    </PublicLayout>
  )
}
