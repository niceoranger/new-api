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
import { useMutation, useQueryClient } from '@tanstack/react-query'
import type { TFunction } from 'i18next'
import { useEffect, useMemo } from 'react'
import { useForm } from 'react-hook-form'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'
import { z } from 'zod'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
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
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Spinner } from '@/components/ui/spinner'
import { createChannel, type TaskPluginOption } from '@/features/channels/api'
import { channelsQueryKeys } from '@/features/channels/lib'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import {
  DEFAULT_POOL_PLUGIN_KEY,
  POOL_CHANNEL_TYPE,
  poolQueryKeys,
} from '../constants'

const FORM_ID = 'pool-create-form'

type CreatePoolFormValues = {
  provider: string
  name: string
  group: string
  models: string
}

function getCreatePoolSchema(t: TFunction) {
  return z.object({
    provider: z.string().trim().min(1, t('Select a provider')),
    name: z.string().trim().min(1, t('Name is required')),
    group: z.string().trim().min(1, t('Group is required')),
    models: z.string().trim().min(1, t('Models are required')),
  })
}

type CreatePoolDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  providers: TaskPluginOption[]
}

export function CreatePoolDialog(props: CreatePoolDialogProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const schema = useMemo(() => getCreatePoolSchema(t), [t])
  const defaultProvider = useMemo(() => {
    if (props.providers.some((item) => item.key === DEFAULT_POOL_PLUGIN_KEY)) {
      return DEFAULT_POOL_PLUGIN_KEY
    }
    return props.providers[0]?.key ?? ''
  }, [props.providers])
  const form = useForm<CreatePoolFormValues>({
    resolver: zodResolver(schema),
    defaultValues: {
      provider: defaultProvider,
      name: '',
      group: 'default',
      models: '',
    },
  })

  useEffect(() => {
    if (!props.open) return
    const current = form.getValues('provider')
    if (!props.providers.some((item) => item.key === current)) {
      form.setValue('provider', defaultProvider)
    }
  }, [defaultProvider, form, props.open, props.providers])

  const mutation = useMutation({
    mutationFn: async (values: CreatePoolFormValues) =>
      requireServerSuccess(
        await createChannel({
          mode: 'single',
          channel: {
            type: POOL_CHANNEL_TYPE,
            name: values.name,
            key: '',
            group: values.group,
            models: values.models,
            setting: JSON.stringify({ task_plugin_key: values.provider }),
          },
        })
      ),
    meta: { errorToast: false },
    onSuccess: () => {
      toast.success(t('Pool channel created'))
      form.reset({
        provider: defaultProvider,
        name: '',
        group: 'default',
        models: '',
      })
      props.onOpenChange(false)
      void queryClient.invalidateQueries({ queryKey: poolQueryKeys.all })
      void queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.lists(),
      })
    },
    onError: (error) => handleServerError(error, t('Failed to create pool')),
  })

  return (
    <Dialog
      open={props.open}
      onOpenChange={props.onOpenChange}
      title={t('Create pool')}
      description={t(
        'Add a pool channel, then sign in the provider accounts it should rotate between.'
      )}
      contentClassName='sm:max-w-lg'
      footer={
        <>
          <Button variant='outline' onClick={() => props.onOpenChange(false)}>
            {t('Cancel')}
          </Button>
          <Button type='submit' form={FORM_ID} disabled={mutation.isPending}>
            {mutation.isPending && <Spinner data-icon='inline-start' />}
            {t('Create')}
          </Button>
        </>
      }
    >
      <Form {...form}>
        <form
          id={FORM_ID}
          className='flex flex-col gap-4'
          onSubmit={form.handleSubmit((values) => mutation.mutate(values))}
        >
          <FormField
            control={form.control}
            name='provider'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Provider')}</FormLabel>
                <FormControl>
                  <NativeSelect
                    {...field}
                    value={field.value}
                    onChange={(event) => field.onChange(event.target.value)}
                  >
                    {props.providers.map((provider) => (
                      <NativeSelectOption
                        key={provider.key}
                        value={provider.key}
                      >
                        {provider.name || provider.key}
                      </NativeSelectOption>
                    ))}
                  </NativeSelect>
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='name'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Pool name')}</FormLabel>
                <FormControl>
                  <Input {...field} />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='group'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Group')}</FormLabel>
                <FormControl>
                  <Input placeholder='default' {...field} />
                </FormControl>
                <FormMessage />
              </FormItem>
            )}
          />
          <FormField
            control={form.control}
            name='models'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Models')}</FormLabel>
                <FormControl>
                  <Input {...field} />
                </FormControl>
                <FormDescription>
                  {t('Models are separated by commas')}
                </FormDescription>
                <FormMessage />
              </FormItem>
            )}
          />
        </form>
      </Form>
    </Dialog>
  )
}
