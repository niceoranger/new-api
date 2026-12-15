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
import { zodResolver } from '@hookform/resolvers/zod'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'

import { MultiSelect } from '@/components/multi-select'
import {
  Field,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
} from '@/components/ui/field'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import type { AdminState, PelicanAction } from '../api'
import { limits, pelicanConfig, type Config } from '../lib/pelican-config'

export function PelicanForm(props: {
  admin: AdminState
  scheduled: boolean
  disabled: boolean
  onSubmit: (
    request: Extract<PelicanAction, { action: 'run' | 'schedule' }>
  ) => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const catalog = props.admin.catalog ?? []
  const saved = props.scheduled ? props.admin.schedule : undefined
  const form = useForm<Config>({
    resolver: zodResolver(pelicanConfig(catalog, props.scheduled)),
    defaultValues: {
      group: saved?.group || catalog[0]?.group || '',
      models: saved?.models ?? [],
      mode: saved?.mode || 'chat',
      concurrency: saved?.concurrency || 3,
      timeout_seconds: saved?.timeout_seconds || 180,
      interval_minutes: saved?.interval_minutes || 180,
      enabled: saved?.enabled ?? false,
    },
  })
  const group = form.watch('group')
  const models = form.watch('models')
  const errors = form.formState.errors
  const available = catalog.find((entry) => entry.group === group)?.models ?? []
  let selectionError = t('Pick at least one model')
  if (errors.models?.type === 'max' || models.length > 64) {
    selectionError = t('Count must be between {{min}} and {{max}}', {
      min: 1,
      max: 64,
    })
  } else if (models.length) {
    selectionError = t(
      'A selected model no longer exists. Reload the model list.'
    )
  }
  const numbers = [
    { name: 'concurrency', label: t('Concurrency') },
    { name: 'timeout_seconds', label: t('Timeout (seconds)') },
    { name: 'interval_minutes', label: t('Test interval (minutes)') },
  ] as const

  function submit(config: Config) {
    if (props.disabled) return
    if (props.scheduled) {
      props.onSubmit({ action: 'schedule', body: config })
      return
    }
    const { group, models, mode, concurrency, timeout_seconds } = config
    props.onSubmit({
      action: 'run',
      body: { group, models, mode, concurrency, timeout_seconds },
    })
  }

  return (
    <form id='pelican-form' noValidate onSubmit={form.handleSubmit(submit)}>
      <FieldGroup className='gap-4'>
        {props.scheduled && (
          <Field>
            <div className='flex items-center gap-2'>
              <Switch
                id='pelican-enabled'
                aria-describedby='pelican-schedule-hint'
                checked={form.watch('enabled')}
                onCheckedChange={(value) => form.setValue('enabled', value)}
              />
              <FieldLabel htmlFor='pelican-enabled'>
                {t('Scheduled checks')}
              </FieldLabel>
            </div>
            <FieldDescription id='pelican-schedule-hint'>
              {t(
                'Scheduled checks are off by default. The first check runs after one interval.'
              )}
            </FieldDescription>
          </Field>
        )}
        <div className='grid gap-3 sm:grid-cols-2'>
          <Field data-invalid={!!errors.group}>
            <FieldLabel htmlFor='pelican-group'>{t('Group')}</FieldLabel>
            <NativeSelect
              id='pelican-group'
              aria-invalid={!!errors.group}
              aria-describedby={
                errors.group ? 'pelican-group-error' : undefined
              }
              {...form.register('group', {
                onChange: () => form.setValue('models', []),
              })}
            >
              {!catalog.some((entry) => entry.group === group) && (
                <NativeSelectOption value={group}>
                  {group || t('Select a group')}
                </NativeSelectOption>
              )}
              {catalog.map((entry) => (
                <NativeSelectOption key={entry.group} value={entry.group}>
                  {entry.group}
                </NativeSelectOption>
              ))}
            </NativeSelect>
            {errors.group && (
              <FieldError id='pelican-group-error'>
                {t('Select a group')}
              </FieldError>
            )}
          </Field>
          <Field>
            <FieldLabel htmlFor='pelican-protocol'>{t('Protocol')}</FieldLabel>
            <NativeSelect id='pelican-protocol' {...form.register('mode')}>
              <NativeSelectOption value='chat'>chat</NativeSelectOption>
              <NativeSelectOption value='responses'>
                responses
              </NativeSelectOption>
            </NativeSelect>
          </Field>
        </div>
        <Field
          data-invalid={!!errors.models}
          aria-invalid={!!errors.models}
          aria-labelledby='pelican-models-label'
          aria-describedby={errors.models ? 'pelican-models-error' : undefined}
        >
          <FieldLabel id='pelican-models-label' htmlFor='pelican-models'>
            {t('Models')} · {formatNumber(models.length, locale)} / 64
          </FieldLabel>
          <MultiSelect
            key={group}
            id='pelican-models'
            placeholder={
              available.length ? t('Select models') : t('No models available')
            }
            maxVisibleChips={4}
            options={available.map((value) => ({ value, label: value }))}
            selected={models}
            onChange={(values) => {
              if (values.length > 64) {
                form.setError('models', { type: 'max' })
                return
              }
              form.setValue('models', values, { shouldValidate: true })
            }}
          />
          {errors.models && (
            <FieldError id='pelican-models-error'>{selectionError}</FieldError>
          )}
        </Field>
        <div className='grid gap-3 sm:grid-cols-2'>
          {numbers.map(({ name, label }) => {
            if (name === 'interval_minutes' && !props.scheduled) return null
            const error = errors[name]
            const range = limits[name]
            return (
              <Field key={name} data-invalid={!!error}>
                <FieldLabel htmlFor={`pelican-${name}`}>{label}</FieldLabel>
                <Input
                  type='number'
                  id={`pelican-${name}`}
                  step={1}
                  {...range}
                  aria-invalid={!!error}
                  aria-describedby={error ? `pelican-${name}-error` : undefined}
                  {...form.register(name, { valueAsNumber: true })}
                />
                {error && (
                  <FieldError id={`pelican-${name}-error`}>
                    {t('Enter a whole number from {{min}} to {{max}}.', {
                      min: formatNumber(range.min, locale),
                      max: formatNumber(range.max, locale),
                    })}
                  </FieldError>
                )}
              </Field>
            )
          })}
        </div>
        {props.admin.prompt && (
          <div className='bg-muted/50 rounded-md p-3 text-xs'>
            <p className='font-medium'>{t('Prompt')}</p>
            <p className='text-muted-foreground mt-1 max-h-24 overflow-auto wrap-anywhere whitespace-pre-wrap'>
              {props.admin.prompt}
            </p>
          </div>
        )}
      </FieldGroup>
    </form>
  )
}
