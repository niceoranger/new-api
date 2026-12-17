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
import { useMutation } from '@tanstack/react-query'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Spinner } from '@/components/ui/spinner'
import { Textarea } from '@/components/ui/textarea'
import {
  importPluginCredentials,
  type PluginImportResult,
} from '@/features/channels/api'
import { handleServerError } from '@/lib/handle-server-error'
import { translateServerText } from '@/lib/server-error-message'

type BatchImportDialogProps = {
  open: boolean
  onOpenChange: (open: boolean) => void
  channelId: number
  pluginName: string
  pluginKey: string
  onDone?: () => void
}

export function BatchImportDialog(props: BatchImportDialogProps) {
  const { t } = useTranslation()
  const signsInAccounts = props.pluginKey === 'codex'
  const [content, setContent] = useState('')
  const [result, setResult] = useState<PluginImportResult | null>(null)
  const mutation = useMutation({
    mutationFn: (value: string) =>
      importPluginCredentials(props.channelId, value),
    meta: { errorToast: false },
    onSuccess: (data) => {
      setResult(data)
      if (data.created > 0) props.onDone?.()
      if (data.failed === 0) {
        toast.success(t('Imported {{count}} accounts', { count: data.created }))
        resetAndClose()
        return
      }
      if (data.created > 0) {
        toast.warning(
          t('Imported {{created}} accounts, {{failed}} failed', {
            created: data.created,
            failed: data.failed,
          })
        )
        return
      }
      toast.error(t('Import failed'))
    },
    onError: (error) => handleServerError(error, t('Import failed')),
  })

  const resetAndClose = () => {
    props.onOpenChange(false)
    setContent('')
    setResult(null)
    mutation.reset()
  }

  const handleOpenChange = (nextOpen: boolean) => {
    if (!nextOpen && mutation.isPending) return
    if (!nextOpen) {
      resetAndClose()
      return
    }
    props.onOpenChange(true)
  }

  const failures = (result?.items ?? []).filter((item) => item.error)
  const pendingLabel = signsInAccounts ? t('Signing in...') : t('Importing...')

  return (
    <Dialog
      open={props.open}
      onOpenChange={handleOpenChange}
      title={t('Batch import accounts')}
      description={
        signsInAccounts
          ? t(
              'Paste accounts for {{name}}. One account per line: email—password—2FA secret. The server signs in and imports each account automatically.',
              { name: props.pluginName }
            )
          : t(
              'Paste credentials for {{name}}. One credential per line, or JSON values.',
              { name: props.pluginName }
            )
      }
      contentClassName='sm:max-w-lg'
      footer={
        <>
          <Button
            variant='outline'
            disabled={mutation.isPending}
            onClick={() => handleOpenChange(false)}
          >
            {t('Cancel')}
          </Button>
          <Button
            type='submit'
            form='pool-batch-import-form'
            disabled={mutation.isPending || content.trim() === ''}
          >
            {mutation.isPending && <Spinner data-icon='inline-start' />}
            {mutation.isPending ? pendingLabel : t('Import')}
          </Button>
        </>
      }
    >
      <form
        id='pool-batch-import-form'
        className='flex flex-col gap-4'
        onSubmit={(event) => {
          event.preventDefault()
          if (content.trim() === '' || mutation.isPending) return
          mutation.mutate(content)
        }}
      >
        <div className='flex flex-col gap-2'>
          <Label htmlFor='pool-batch-import-content'>{t('Credentials')}</Label>
          <Textarea
            id='pool-batch-import-content'
            rows={8}
            value={content}
            disabled={mutation.isPending}
            spellCheck={false}
            className='min-h-40 font-mono text-sm'
            placeholder={
              signsInAccounts
                ? t('email—password—2FA secret, one per line')
                : t('Paste one credential per line, or paste JSON objects')
            }
            onChange={(event) => setContent(event.target.value)}
          />
          <p className='text-muted-foreground text-xs'>
            {signsInAccounts
              ? t(
                  'Use the format email—password—2FA secret. Passwords and 2FA secrets are used only for sign-in and are never stored.'
                )
              : t(
                  'Each line or JSON value is imported as one account. The provider decides which credential formats it accepts.'
                )}
          </p>
        </div>
        {result && (
          <div className='flex flex-col gap-2'>
            <p className='text-sm'>
              {t('Imported {{created}} of {{total}} accounts', {
                created: result.created,
                total: result.total,
              })}
            </p>
            {failures.length > 0 && (
              <ul className='max-h-40 space-y-1 overflow-y-auto rounded-md border p-3 font-mono text-xs break-all'>
                {failures.map((item) => (
                  <li key={item.index}>
                    #{item.index}
                    {item.label ? ` ${item.label}` : ''}:{' '}
                    {translateServerText(t, item.error ?? '')}
                  </li>
                ))}
              </ul>
            )}
          </div>
        )}
      </form>
    </Dialog>
  )
}
