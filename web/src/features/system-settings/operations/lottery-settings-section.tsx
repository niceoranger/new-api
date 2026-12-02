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
import { useForm, type Resolver } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import * as z from 'zod'

import {
  Form,
  FormControl,
  FormDescription,
  FormField,
  FormItem,
  FormLabel,
  FormMessage,
} from '@/components/ui/form'
import { Input } from '@/components/ui/input'
import { Switch } from '@/components/ui/switch'
import { Textarea } from '@/components/ui/textarea'

import {
  SettingsForm,
  SettingsFormGrid,
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'
import { SettingsPageFormActions } from '../components/settings-page-context'
import { SettingsSection } from '../components/settings-section'
import { useResetForm } from '../hooks/use-reset-form'
import { useUpdateOption } from '../hooks/use-update-option'

// Field names stay free of dots: react-hook-form treats a dot as a nested
// path, which would make the form read undefined initial values and submit a
// `lottery_setting` object instead of the `lottery_setting.*` option keys.
type LotteryFormValues = {
  enabled: boolean
  timezone: string
  daily_budget_quota: number
  prizes: string
}

type LotterySettingsSectionProps = {
  defaultValues: LotteryFormValues
}

export function LotterySettingsSection(props: LotterySettingsSectionProps) {
  const { t } = useTranslation()
  const updateOption = useUpdateOption()

  const schema = z.object({
    enabled: z.boolean(),
    timezone: z.string().min(1, {
      error: () => t('Timezone is required'),
    }),
    daily_budget_quota: z.coerce.number().int().min(0, {
      error: () => t('Daily budget cannot be negative'),
    }),
    prizes: z.string().refine(
      (value) => {
        if (!value.trim()) return true
        try {
          const parsed = JSON.parse(value)
          return Array.isArray(parsed)
        } catch {
          return false
        }
      },
      { error: () => t('Prizes must be a valid JSON array') }
    ),
  })

  const form = useForm<LotteryFormValues>({
    resolver: zodResolver(schema) as unknown as Resolver<LotteryFormValues>,
    defaultValues: props.defaultValues,
  })

  useResetForm(form, props.defaultValues)

  const onSubmit = async (data: LotteryFormValues) => {
    const updates: Array<{ key: string; value: string }> = []
    if (data.enabled !== props.defaultValues.enabled) {
      updates.push({
        key: 'lottery_setting.enabled',
        value: String(data.enabled),
      })
    }
    if (data.timezone !== props.defaultValues.timezone) {
      updates.push({
        key: 'lottery_setting.timezone',
        value: data.timezone.trim(),
      })
    }
    if (data.daily_budget_quota !== props.defaultValues.daily_budget_quota) {
      updates.push({
        key: 'lottery_setting.daily_budget_quota',
        value: String(data.daily_budget_quota),
      })
    }
    if (data.prizes !== props.defaultValues.prizes) {
      // An emptied table restores the built-in prize table; the backend
      // understands an empty JSON array, not an empty string.
      updates.push({
        key: 'lottery_setting.prizes',
        value: data.prizes.trim() === '' ? '[]' : data.prizes.trim(),
      })
    }
    for (const update of updates) {
      await updateOption.mutateAsync(update)
    }
  }

  return (
    <SettingsSection title={t('Daily Lottery')}>
      <Form {...form}>
        <SettingsForm onSubmit={form.handleSubmit(onSubmit)}>
          <SettingsPageFormActions
            onSave={form.handleSubmit(onSubmit)}
            isSaving={updateOption.isPending}
          />

          <FormField
            control={form.control}
            name='enabled'
            render={({ field }) => (
              <SettingsSwitchItem>
                <SettingsSwitchContent>
                  <FormLabel>{t('Enable Daily Lottery')}</FormLabel>
                  <FormDescription>
                    {t(
                      'Allow each signed-in user to draw once per day. Disabled by default.'
                    )}
                  </FormDescription>
                </SettingsSwitchContent>
                <FormControl>
                  <Switch
                    checked={field.value}
                    onCheckedChange={field.onChange}
                  />
                </FormControl>
              </SettingsSwitchItem>
            )}
          />

          <SettingsFormGrid>
            <FormField
              control={form.control}
              name='timezone'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Timezone')}</FormLabel>
                  <FormControl>
                    <Input placeholder='Asia/Shanghai' {...field} />
                  </FormControl>
                  <FormDescription>
                    {t(
                      'IANA timezone used to split daily draws, for example Asia/Shanghai.'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />

            <FormField
              control={form.control}
              name='daily_budget_quota'
              render={({ field }) => (
                <FormItem>
                  <FormLabel>{t('Daily Budget (Quota)')}</FormLabel>
                  <FormControl>
                    <Input
                      type='number'
                      min={0}
                      step={1}
                      {...field}
                      onChange={(event) =>
                        field.onChange(Number(event.target.value))
                      }
                    />
                  </FormControl>
                  <FormDescription>
                    {t(
                      'Maximum quota paid out per day. Zero disables the cap.'
                    )}
                  </FormDescription>
                  <FormMessage />
                </FormItem>
              )}
            />
          </SettingsFormGrid>

          <FormField
            control={form.control}
            name='prizes'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Prize Table')}</FormLabel>
                <FormControl>
                  <Textarea
                    rows={8}
                    placeholder={t(
                      '[{"label":"lottery.prize.thanks","quota":0,"weight":4500}]'
                    )}
                    {...field}
                  />
                </FormControl>
                <FormDescription>
                  {t(
                    'JSON array of {label, quota, weight}. Leave empty to use the built-in prize table.'
                  )}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
        </SettingsForm>
      </Form>
    </SettingsSection>
  )
}
