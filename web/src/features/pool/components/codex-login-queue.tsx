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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { z } from 'zod'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'
import { PluginLoginDialog } from '@/features/channels/components/dialogs/plugin-login-dialog'
import type { PluginIconInput } from '@/features/task-plugins/lib/plugin-icon'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import type { PoolAccount } from '../types'

type Entry = {
  email: string
  status: 'pending' | 'success' | 'failed' | 'review'
  actual?: string
}

const emailSchema = z.email().max(254)

function previewEmails(text: string, accounts: PoolAccount[]) {
  const seen = new Set(
    accounts
      .flatMap((account) => [account.label, account.accountId ?? ''])
      .map((value) => value.trim().toLowerCase())
  )
  const entries: Entry[] = []
  const invalid: number[] = []
  let duplicates = 0
  for (const [index, line] of text.split(/\r?\n/).entries()) {
    const email = line.trim().toLowerCase()
    if (!email) continue
    if (email.includes('----') || !emailSchema.safeParse(email).success) {
      invalid.push(index + 1)
    } else if (seen.has(email)) {
      duplicates++
    } else {
      seen.add(email)
      entries.push({ email, status: 'pending' })
    }
  }
  return { entries, invalid, duplicates }
}

export function CodexLoginQueue(props: {
  channelId: number
  plugin: PluginIconInput
  accounts: PoolAccount[]
  onClose: () => void
  onSaved: () => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [text, setText] = useState('')
  const [rejected, setRejected] = useState(false)
  const [queue, setQueue] = useState<Entry[]>([])
  const [running, setRunning] = useState(false)
  const preview = previewEmails(text, props.accounts)
  const editing = queue.length === 0
  const rows = editing ? preview.entries : queue
  const index = queue.findIndex((row) => row.status === 'pending')
  const current = queue[index]
  const failed = queue.filter((row) => row.status === 'failed').length
  const labels = {
    success: t('Success'),
    failed: t('Failed'),
    pending: t('Pending'),
    review: t('Check account'),
  }

  if (running && current) {
    return (
      <PluginLoginDialog
        key={current.email}
        open
        channelId={props.channelId}
        keyIndex={null}
        add
        plugin={props.plugin}
        description={
          <span role='status' className='break-all'>
            {formatNumber(index + 1, locale)} /{' '}
            {formatNumber(queue.length, locale)} · {current.email}
          </span>
        }
        onOpenChange={(open) => {
          if (!open) setRunning(false)
        }}
        onDeferFailure={() =>
          setQueue(
            queue.map((row) =>
              row === current ? { ...row, status: 'failed' } : row
            )
          )
        }
        onDone={(credential) => {
          const actual = credential?.label?.trim().toLowerCase()
          if (actual === current.email) {
            setQueue(
              queue.map((row) =>
                row === current ? { ...row, status: 'success' } : row
              )
            )
          } else {
            // The provider account is already saved. Never credit an unverified target.
            setRunning(false)
            setQueue(
              queue.map((row, i) => {
                if (i === index) return { ...row, status: 'review', actual }
                if (row.email === actual) return { ...row, status: 'success' }
                return row
              })
            )
          }
          props.onSaved()
        }}
      />
    )
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      title={t('Sequential sign-in')}
      description={
        editing &&
        t(
          'One email per line. Confirm each account on the official site. Never paste passwords or verification keys.'
        )
      }
      bodyClassName='flex flex-col gap-3'
      contentClassName='sm:max-w-lg'
      footer={
        <>
          <Button variant='outline' onClick={props.onClose}>
            {t('Close')}
          </Button>
          {editing && (
            <Button
              disabled={!rows.length || !!preview.invalid.length || rejected}
              onClick={() => {
                setQueue(rows)
                setText('')
                setRunning(true)
              }}
            >
              {t('Start authorization')}
            </Button>
          )}
          {current && (
            <Button onClick={() => setRunning(true)}>{t('Continue')}</Button>
          )}
          {!current && failed > 0 && (
            <Button
              onClick={() => {
                setQueue(
                  queue.map((row) =>
                    row.status === 'failed'
                      ? { ...row, status: 'pending' }
                      : row
                  )
                )
                setRunning(true)
              }}
            >
              {t('Retry failed')}
            </Button>
          )}
        </>
      }
    >
      {editing && (
        <>
          <Label htmlFor='codex-emails'>{t('Email list')}</Label>
          <Textarea
            id='codex-emails'
            rows={5}
            autoComplete='off'
            spellCheck={false}
            value={text}
            aria-invalid={rejected || preview.invalid.length > 0}
            onChange={(event) => {
              const value = event.target.value
              if (value.includes('----')) {
                setRejected(true)
                setText('')
                return
              }
              setRejected(false)
              setText(value)
            }}
          />
          {rejected && (
            <p role='alert' className='text-destructive'>
              {t('Paste email addresses only.')}
            </p>
          )}
          {preview.invalid.length > 0 && (
            <p role='alert' className='text-destructive'>
              {t('Invalid lines: {{lines}}', {
                lines: preview.invalid
                  .map((line) => formatNumber(line, locale))
                  .join(', '),
              })}
            </p>
          )}
          <p role='status'>
            {t('Ready: {{ready}} · Duplicates skipped: {{duplicates}}', {
              ready: formatNumber(rows.length, locale),
              duplicates: formatNumber(preview.duplicates, locale),
            })}
          </p>
        </>
      )}
      {!editing && (
        <div role='status' className='flex flex-wrap gap-3 text-sm'>
          {Object.entries(labels).map(([status, label]) => (
            <span key={status}>
              {label}{' '}
              {formatNumber(
                queue.filter((row) => row.status === status).length,
                locale
              )}
            </span>
          ))}
        </div>
      )}
      {rows.length > 0 && (
        <ol className='max-h-60 divide-y overflow-auto text-sm'>
          {rows.map((row) => (
            <li
              key={row.email}
              className='flex flex-wrap justify-between gap-2 py-2'
            >
              <span className='break-all'>{row.email}</span>
              {!editing && <span>{labels[row.status]}</span>}
              {row.status === 'review' && (
                <p role='alert' className='text-destructive w-full break-words'>
                  {t(
                    'Account saved. Check the email in the pool before continuing.'
                  )}{' '}
                  {row.actual}
                  <Button
                    size='sm'
                    variant='outline'
                    className='ms-2'
                    aria-label={`${t('Retry')} ${row.email}`}
                    onClick={() => {
                      setQueue(
                        queue.map((item) =>
                          item === row
                            ? { email: row.email, status: 'pending' }
                            : item
                        )
                      )
                      setRunning(true)
                    }}
                  >
                    {t('Retry')}
                  </Button>
                </p>
              )}
            </li>
          ))}
        </ol>
      )}
    </Dialog>
  )
}
