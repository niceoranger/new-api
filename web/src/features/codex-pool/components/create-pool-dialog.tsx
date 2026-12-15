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
import { useMemo } from 'react'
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
import { Spinner } from '@/components/ui/spinner'
import { createChannel } from '@/features/channels/api'
import { channelsQueryKeys } from '@/features/channels/lib'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'

import {
  CODEX_POOL_CHANNEL_TYPE,
  CODEX_POOL_PLUGIN_KEY,
  codexPoolQueryKeys,
} from '../constants'

const FORM_ID = 'codex-pool-create-form'

type CreatePoolFormValues = {
  name: string
  group: string
  models: string
}

function getCreatePoolSchema(t: TFunction) {
  return z.object({
    name: z.string().trim().min(1, t('Name is required')),
    group: z.string().trim().min(1, t('Group is required')),
    models: z.string().trim().min(1, t('Models are required')),
  })
}

type CreatePoolDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
}

export function CreatePoolDialog(props: CreatePoolDialogProps) {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const schema = useMemo(() => getCreatePoolSchema(t), [t])
  const form = useForm<CreatePoolFormValues>({
    resolver: zodResolver(schema),
    defaultValues: { name: '', group: 'default', models: '' },
  })
  const mutation = useMutation({
    mutationFn: async (values: CreatePoolFormValues) =>
      requireServerSuccess(
        await createChannel({
          mode: 'single',
          channel: {
            type: CODEX_POOL_CHANNEL_TYPE,
            name: values.name,
            key: '',
            group: values.group,
            models: values.models,
            setting: JSON.stringify({ task_plugin_key: CODEX_POOL_PLUGIN_KEY }),
          },
        })
      ),
    meta: { errorToast: false },
    onSuccess: () => {
      toast.success(t('Pool channel created'))
      form.reset()
      props.onOpenChange(false)
      void queryClient.invalidateQueries({ queryKey: codexPoolQueryKeys.all })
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
      title={t('Create Codex pool')}
      description={t(
        'Add a pool channel, then sign in the ChatGPT accounts it should rotate between.'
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
            name='name'
            render={({ field }) => (
              <FormItem>
                <FormLabel>{t('Pool name')}</FormLabel>
                <FormControl>
                  <Input placeholder={t('Codex pool')} {...field} />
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
                  <Input placeholder='gpt-5-codex,gpt-5.1-codex' {...field} />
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
