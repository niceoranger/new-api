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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { CalendarClock, Play, Square } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import { FieldError } from '@/components/ui/field'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { getServerErrorMessage } from '@/lib/server-error-message'

import {
  getPelican,
  updatePelican,
  type AdminState,
  type PelicanAction,
  type RetryRound,
} from '../api'
import { checkTime } from '../lib/pelican-result'
import { PelicanForm } from './PelicanForm'

type BillableAction = Exclude<PelicanAction, { action: 'stop' }>

export function PelicanControls(props: { userId: number; running: boolean }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const client = useQueryClient()
  const [dialog, setDialog] = useState<BillableAction['action'] | null>(null)
  const [confirm, setConfirm] = useState<BillableAction | null>(null)
  const [stoppingId, setStoppingId] = useState('')
  const admin = useQuery({
    queryKey: ['pelican', props.userId, 'admin'],
    queryFn: ({ signal }) => getPelican<AdminState>('/admin', signal),
    refetchInterval: (q) =>
      props.running || q.state.data?.active_id ? 3000 : 15000,
    retry: false,
    meta: { errorToast: false },
  })
  const mutation = useMutation({
    mutationFn: updatePelican,
    retry: false,
    meta: { errorToast: false },
    onSuccess: async (_, request) => {
      setConfirm(null)
      setDialog(null)
      if (request.action === 'stop') setStoppingId(request.body.task_id)
      toast.success(
        request.action === 'schedule'
          ? t('Saved successfully')
          : t('Operation successful')
      )
      await client.invalidateQueries({ queryKey: ['pelican', props.userId] })
    },
  })

  if (admin.isPending) {
    return <LoadingState inline size='sm' message={t('Loading...')} />
  }
  if (admin.isError) {
    return (
      <div className='flex flex-wrap items-center gap-2'>
        <FieldError>{getServerErrorMessage(admin.error)}</FieldError>
        <Button
          variant='outline'
          size='sm'
          onClick={() => void admin.refetch()}
        >
          {t('Retry')}
        </Button>
      </div>
    )
  }
  const data = admin.data
  const active = !!data.active_id || props.running
  const rounds = data.retry ?? []
  const busy = mutation.isPending
  const stopping =
    (busy && mutation.variables.action === 'stop') ||
    (!!data.active_id && stoppingId === data.active_id)
  const blocked = busy || (active && dialog !== 'schedule')
  const warning = t(
    'Each check calls the selected models and may incur charges. Scheduled checks repeat automatically.'
  )
  const titles = {
    run: t('Run now'),
    schedule: t('Schedule'),
    retry: t('Retry failed models'),
  }
  const error = mutation.isError && (
    <FieldError>{getServerErrorMessage(mutation.error)}</FieldError>
  )
  const outdated =
    confirm?.action === 'retry' &&
    !rounds.some(
      (round) =>
        round.task_id === confirm.body.task_id &&
        confirm.body.models.every((model) => round.models.includes(model))
    )
  const confirmRound =
    confirm?.action === 'retry'
      ? rounds.find((round) => round.task_id === confirm.body.task_id)
      : undefined

  function retry(round: RetryRound, models: string[]) {
    if (!blocked) {
      setConfirm({
        action: 'retry',
        body: { task_id: round.task_id, models },
      })
    }
  }

  return (
    <div className='flex flex-wrap items-center gap-2'>
      {data.schedule.enabled && !!data.next_at && (
        <span className='text-muted-foreground text-xs'>
          {t('Next run')} · {checkTime(data.next_at, locale)}
        </span>
      )}
      <Button
        size='sm'
        variant='outline'
        disabled={busy}
        onClick={() => setDialog('schedule')}
      >
        <CalendarClock aria-hidden='true' />
        {t('Schedule')} · {data.schedule.enabled ? t('Enabled') : t('Disabled')}
      </Button>
      {rounds.length > 0 && !active && (
        <Button
          size='sm'
          variant='outline'
          disabled={busy}
          onClick={() => setDialog('retry')}
        >
          {titles.retry}
        </Button>
      )}
      {active ? (
        <Button
          size='sm'
          variant='destructive'
          disabled={busy || stopping || !data.active_id}
          onClick={() => {
            if (data.active_id) {
              mutation.mutate({
                action: 'stop',
                body: { task_id: data.active_id },
              })
            }
          }}
        >
          <Square aria-hidden='true' />
          {stopping ? t('Stopping...') : t('Stop')}
        </Button>
      ) : (
        <Button size='sm' disabled={busy} onClick={() => setDialog('run')}>
          <Play aria-hidden='true' />
          {titles.run}
        </Button>
      )}
      {!dialog && error}
      {dialog && (
        <Dialog
          open
          onOpenChange={(open) => {
            if (!open && !busy) {
              setDialog(null)
              mutation.reset()
            }
          }}
          title={titles[dialog]}
          description={warning}
          contentClassName='sm:max-w-xl'
          footer={
            <>
              <Button
                variant='outline'
                disabled={busy}
                onClick={() => {
                  setDialog(null)
                  mutation.reset()
                }}
              >
                {t('Cancel')}
              </Button>
              {dialog === 'retry' ? (
                rounds.length === 1 && (
                  <Button
                    disabled={blocked || !rounds[0].models.length}
                    onClick={() => retry(rounds[0], rounds[0].models)}
                  >
                    {t('Retry all')}
                  </Button>
                )
              ) : (
                <Button type='submit' form='pelican-form' disabled={blocked}>
                  {dialog === 'schedule' ? t('Save') : t('Run')}
                </Button>
              )}
            </>
          }
        >
          {dialog === 'retry' ? (
            <div className='flex flex-col gap-4'>
              {rounds.map((round) => (
                <section key={round.task_id} className='flex flex-col gap-2'>
                  <div className='flex items-center justify-between gap-3'>
                    <span className='text-muted-foreground text-xs'>
                      {round.group} · {round.mode}
                    </span>
                    {rounds.length > 1 && (
                      <Button
                        size='sm'
                        variant='outline'
                        disabled={blocked}
                        aria-label={`${t('Retry all')} · ${round.group} · ${round.mode}`}
                        onClick={() => retry(round, round.models)}
                      >
                        {t('Retry all')}
                      </Button>
                    )}
                  </div>
                  <ul className='divide-y'>
                    {round.models.map((model) => (
                      <li
                        key={model}
                        className='flex items-center justify-between gap-3 py-2'
                      >
                        <span className='font-mono text-xs wrap-anywhere'>
                          {model}
                        </span>
                        <Button
                          size='sm'
                          variant='outline'
                          aria-label={
                            rounds.length > 1
                              ? `${t('Retry')} · ${round.group} · ${round.mode} · ${model}`
                              : `${t('Retry')} · ${model}`
                          }
                          disabled={blocked}
                          onClick={() => retry(round, [model])}
                        >
                          {t('Retry')}
                        </Button>
                      </li>
                    ))}
                  </ul>
                </section>
              ))}
            </div>
          ) : (
            <PelicanForm
              admin={data}
              scheduled={dialog === 'schedule'}
              disabled={blocked}
              onSubmit={(request) => {
                if (request.action === 'schedule' && !request.body.enabled) {
                  mutation.mutate(request)
                } else setConfirm(request)
              }}
            />
          )}
          {!confirm && error}
          {confirm && (
            <ConfirmDialog
              open
              title={titles[confirm.action]}
              desc={warning}
              confirmText={t('Confirm')}
              onOpenChange={(open) => {
                if (!open && !busy) {
                  setConfirm(null)
                  mutation.reset()
                }
              }}
              disabled={blocked || outdated}
              isLoading={busy}
              handleConfirm={() => mutation.mutate(confirm)}
            >
              <div className='flex min-w-0 flex-col gap-1 text-sm wrap-anywhere'>
                {confirm.action === 'retry' ? (
                  confirmRound && (
                    <p>
                      {confirmRound.group} · {confirmRound.mode}
                    </p>
                  )
                ) : (
                  <p>
                    {confirm.body.group} · {confirm.body.mode}
                  </p>
                )}
                {confirm.action === 'schedule' && (
                  <p>
                    {t('Test interval (minutes)')} ·{' '}
                    {formatNumber(confirm.body.interval_minutes, locale)}
                  </p>
                )}
                <p className='max-h-40 overflow-auto font-mono text-xs'>
                  {confirm.body.models.join(', ')}
                </p>
                {outdated && (
                  <FieldError>
                    {t('The retry list changed. Review the latest results.')}
                  </FieldError>
                )}
                {error}
              </div>
            </ConfirmDialog>
          )}
        </Dialog>
      )}
    </div>
  )
}
