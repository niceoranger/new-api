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
import { Plus, Trash2 } from 'lucide-react'
import { useMemo, type ComponentProps } from 'react'
import { useFieldArray, useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'
import { FieldSet } from '@/components/ui/field'
import {
  Form,
  FormControl,
  FormField,
  FormItem,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'

import { FormDirtyIndicator } from '../components/form-dirty-indicator'
import { FormNavigationGuard } from '../components/form-navigation-guard'
import { SettingsForm } from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useUpdateOption } from '../hooks/use-update-option'
import { safeJsonParse } from '../utils/json-parser'
import { isObjectRecord } from '../utils/json-validators'

const discount = z.object({
  model: z.string().trim().min(1, 'Model name is required'),
  channelId: z
    .string()
    .refine(
      (id) => /^[1-9]\d{0,18}$/.test(id) && BigInt(id) <= 9223372036854775807n,
      'Enter a valid channel ID.'
    ),
  multiplier: z
    .string()
    .refine(
      (value) => Number(value) > 0,
      'Discount rate must be greater than 0'
    )
    .refine((value) => Number(value) <= 1, 'Discount rate must be ≤ 1'),
})
const schema = z.object({ rows: z.array(discount) })
type Discount = z.infer<typeof discount>

// The option is replaced in full. Never turn a malformed entry into a partial draft.
function parseDiscounts(value: string): z.infer<typeof schema> | undefined {
  const parsed = safeJsonParse(value, { silent: true })
  if (!isObjectRecord(parsed)) return
  const rows: Discount[] = []
  for (const [model, channels] of Object.entries(parsed)) {
    if (model !== model.trim() || !isObjectRecord(channels)) return
    const entries = Object.entries(channels)
    if (!entries.length) return
    for (const [channelId, multiplier] of entries) {
      if (typeof multiplier !== 'number') return
      rows.push({ model, channelId, multiplier: String(multiplier) })
    }
  }
  return schema.safeParse({ rows }).data
}

export function ChannelDiscountsSection(props: { defaultValue: string }) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()
  const values = useMemo(
    () => parseDiscounts(props.defaultValue),
    [props.defaultValue]
  )
  const form = useForm({ resolver: zodResolver(schema), values })
  const { fields, append, remove } = useFieldArray({
    control: form.control,
    name: 'rows',
  })
  const { isDirty, isSubmitting } = form.formState
  const isSaving = isSubmitting || updateOption.isPending

  if (!values) return <ErrorState title={t('Invalid channel multipliers')} />

  const onSubmit = form.handleSubmit((data) => {
    if (!isDirty || updateOption.isPending) return
    const ratios: Record<string, Record<string, number>> = Object.create(null)
    for (const [index, row] of data.rows.entries()) {
      const channels = (ratios[row.model] ??= {})
      if (Object.hasOwn(channels, row.channelId)) {
        form.setError(
          `rows.${index}.channelId`,
          {
            message: t('This model and channel already have a discount.'),
          },
          { shouldFocus: true }
        )
        return
      }
      channels[row.channelId] = Number(row.multiplier)
    }
    updateOption.mutate(
      { key: 'ChannelModelRatio', value: JSON.stringify(ratios) },
      { onSuccess: () => form.reset(data) }
    )
  })

  const inputColumn = (
    id: keyof Discount,
    header: string,
    inputProps?: ComponentProps<typeof Input>
  ): StaticDataTableColumn<(typeof fields)[number]> => ({
    id,
    header,
    cell: (_, index) => (
      <FormField
        control={form.control}
        name={`rows.${index}.${id}`}
        render={({ field }) => (
          <FormItem>
            <FormControl>
              <Input {...field} {...inputProps} aria-label={header} />
            </FormControl>
            <FormMessage className='whitespace-normal' />
          </FormItem>
        )}
      />
    ),
  })

  return (
    <SettingsSection title={t('Channel discounts')}>
      <FormNavigationGuard when={isDirty} />
      <FormDirtyIndicator isDirty={isDirty} />
      <Form {...form}>
        <SettingsForm onSubmit={onSubmit} noValidate>
          <SettingsPageFormActions
            onSave={onSubmit}
            onReset={() => form.reset()}
            isSaveDisabled={!isDirty}
            isResetDisabled={!isDirty}
            isSaving={isSaving}
          />
          <FieldSet className='min-w-0' disabled={isSaving}>
            <div className='flex flex-wrap items-center justify-between gap-3'>
              <p className='text-muted-foreground max-w-prose text-sm'>
                {t(
                  'Applies only to standard relay requests with expression pricing (tiered_expr). A multiplier of 0.15 charges 15% of the model price. Tool fees are unchanged.'
                )}
              </p>
              <Button
                type='button'
                size='sm'
                variant='outline'
                onClick={() =>
                  append({ model: '', channelId: '', multiplier: '' })
                }
              >
                <Plus data-icon='inline-start' />
                {t('Add rule')}
              </Button>
            </div>
            <StaticDataTable
              tableProps={{ 'aria-label': t('Channel discounts') }}
              data={fields}
              getRowKey={(row) => row.id}
              emptyContent={t('No rules yet')}
              columns={[
                inputColumn('model', t('Billing model'), {
                  className: 'min-w-48',
                }),
                inputColumn('channelId', t('Channel ID'), {
                  inputMode: 'numeric',
                }),
                inputColumn('multiplier', t('Multiplier'), {
                  type: 'number',
                  min: 0,
                  max: 1,
                  step: 'any',
                }),
                {
                  id: 'actions',
                  header: t('Actions'),
                  className: 'text-right',
                  cellClassName: 'text-right',
                  cell: (_, index) => (
                    <Button
                      type='button'
                      variant='ghost'
                      size='icon-sm'
                      aria-label={t('Remove')}
                      onClick={() => remove(index)}
                    >
                      <Trash2 className='text-destructive' />
                    </Button>
                  ),
                },
              ]}
            />
          </FieldSet>
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
