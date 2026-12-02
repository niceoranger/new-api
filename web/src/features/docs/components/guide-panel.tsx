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
import { Info, Terminal } from 'lucide-react'
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { getLobeIcon } from '@/lib/lobe-icon'
import { cn } from '@/lib/utils'

import type { TutorialGuide, TutorialStep } from '../content'
import { CommandRow, FileCard } from './code-card'
import { InlineText } from './inline-text'

interface GuidePanelProps {
  guides: TutorialGuide[]
  activeKey: string
  onSelect: (key: string) => void
  model: string
  onModelChange: (model: string) => void
  /** Models published by this deployment; empty when none are configured yet */
  modelOptions: string[]
  baseUrl: string
}

function StepBody(props: { step: TutorialStep }) {
  const step = props.step

  return (
    <div className='min-w-0 flex-1 space-y-3'>
      {step.heading && (
        <h4 className='border-primary/60 text-foreground border-l-2 pl-2.5 text-sm font-semibold'>
          {step.heading}
        </h4>
      )}
      <p className='text-foreground/90 text-sm leading-relaxed whitespace-pre-line'>
        <InlineText text={step.text} />
      </p>
      {step.commands?.map((command) => (
        <CommandRow key={command} command={command} />
      ))}
      {step.appendText && (
        <p className='text-foreground/90 text-sm leading-relaxed'>
          <InlineText text={step.appendText} />
        </p>
      )}
      {step.appendCommands?.map((command) => (
        <CommandRow key={command} command={command} />
      ))}
      {step.file && (
        <FileCard file={step.file} plain={step.file.language === 'text'} />
      )}
      {step.files?.map((file) => (
        <FileCard
          key={file.path}
          file={file}
          plain={file.language === 'text'}
        />
      ))}
    </div>
  )
}

export function GuidePanel(props: GuidePanelProps) {
  const { t } = useTranslation()
  const active = props.guides.find((guide) => guide.key === props.activeKey)

  // Number only the steps that show text, so heading-only rows do not consume one
  const numbers = useMemo(() => {
    let current = 0
    return (active?.steps ?? []).map((step) => {
      if (!step.text) return null
      current += 1
      return current
    })
  }, [active])

  return (
    <div className='space-y-5'>
      <div className='flex flex-wrap items-center gap-x-3 gap-y-2'>
        <span className='text-muted-foreground text-sm'>
          {t('docs.exampleModel')}
        </span>
        {props.modelOptions.length > 0 ? (
          <NativeSelect
            value={props.model}
            onChange={(event) => props.onModelChange(event.target.value)}
            aria-label={t('docs.exampleModel')}
            className='w-56'
          >
            {props.modelOptions.map((name) => (
              <NativeSelectOption key={name} value={name}>
                {name}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        ) : (
          <Input
            value={props.model}
            onChange={(event) => props.onModelChange(event.target.value)}
            aria-label={t('docs.exampleModel')}
            placeholder='YOUR_MODEL_ID'
            className='w-56'
          />
        )}
        <span className='text-muted-foreground text-xs'>
          {t('docs.exampleModelHint')}
        </span>
      </div>

      <div className='flex flex-wrap items-center gap-2'>
        <span className='text-muted-foreground mr-1 text-sm'>
          {t('docs.client')}
        </span>
        {props.guides.map((guide) => {
          const selected = guide.key === props.activeKey
          return (
            <Button
              key={guide.key}
              type='button'
              variant='outline'
              size='sm'
              aria-pressed={selected}
              onClick={() => props.onSelect(guide.key)}
              className={cn(
                'h-8 gap-1.5 rounded-full px-3.5 text-[13px] font-medium',
                selected &&
                  'border-primary bg-primary/10 text-primary hover:bg-primary/15 hover:text-primary'
              )}
            >
              <span className='flex size-4 shrink-0 items-center justify-center'>
                {guide.icon ? (
                  getLobeIcon(guide.icon, 16)
                ) : (
                  <Terminal className='size-3.5' aria-hidden='true' />
                )}
              </span>
              <span>{guide.name}</span>
            </Button>
          )
        })}
      </div>

      <div className='border-border border-t' />

      {active && (
        <div className='space-y-5'>
          <div className='flex flex-wrap items-center gap-2 text-xs'>
            <span className='bg-muted text-muted-foreground rounded-full px-2.5 py-0.5 font-mono'>
              {active.endpoint}
            </span>
            <span className='text-muted-foreground font-mono'>
              {props.baseUrl}
            </span>
          </div>

          {active.intro && (
            <p className='text-foreground/80 text-sm leading-relaxed'>
              <InlineText text={active.intro} />
            </p>
          )}

          <ol className='space-y-6'>
            {active.steps.map((step, index) => (
              <li key={`${active.key}-${String(index)}`} className='flex gap-3'>
                {numbers[index] !== null && (
                  <span className='text-foreground shrink-0 pt-0.5 text-sm font-semibold tabular-nums'>
                    {numbers[index]}.
                  </span>
                )}
                <StepBody step={step} />
              </li>
            ))}
          </ol>

          {active.notes && active.notes.length > 0 && (
            <div className='border-border bg-muted/40 space-y-2 rounded-xl border p-4'>
              <p className='text-foreground flex items-center gap-1.5 text-sm font-semibold'>
                <Info className='size-4' aria-hidden='true' />
                {t('docs.notesTitle')}
              </p>
              {active.notes.map((note) => (
                <p
                  key={note}
                  className='text-foreground/80 text-sm leading-relaxed'
                >
                  <InlineText text={note} />
                </p>
              ))}
            </div>
          )}

          {active.extra && (
            <div className='border-border bg-muted/40 space-y-3 rounded-xl border p-4'>
              <p className='text-foreground/90 text-sm leading-relaxed'>
                <InlineText text={active.extra.text} />
              </p>
              {active.extra.commands.map((command) => (
                <CommandRow key={command} command={command} />
              ))}
            </div>
          )}

          {active.tip && (
            <p className='border-primary/30 bg-primary/5 text-primary rounded-lg border px-4 py-3 text-xs leading-relaxed'>
              {active.tip}
            </p>
          )}

          <p className='text-muted-foreground/70 text-xs leading-relaxed'>
            {t('docs.configNote')}
          </p>
        </div>
      )}
    </div>
  )
}
