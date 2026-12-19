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
import { Link } from '@tanstack/react-router'
import { LogIn, Plus, RefreshCw, Trash2, Upload } from 'lucide-react'
import { useMemo, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import {
  StaticDataTable,
  type StaticDataTableColumn,
} from '@/components/data-table'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import {
  deleteChannel,
  deleteMultiKey,
  disableMultiKey,
  enableMultiKey,
  getPluginCredentials,
  updateChannel,
  updateChannelBalance,
  updateChannelStatus,
} from '@/features/channels/api'
import { MultiKeyManageDialog } from '@/features/channels/components/dialogs/multi-key-manage-dialog'
import { CHANNEL_STATUS } from '@/features/channels/constants'
import { channelsQueryKeys } from '@/features/channels/lib'
import type { Channel, ChannelInfo } from '@/features/channels/types'
import { PluginIcon } from '@/features/task-plugins/components/plugin-icon'
import type { PluginIconInput } from '@/features/task-plugins/lib/plugin-icon'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import {
  getServerErrorMessage,
  requireServerSuccess,
} from '@/lib/server-error-message'
import { cn } from '@/lib/utils'

import { listMultiKeyStatuses } from '../api'
import { poolQueryKeys } from '../constants'
import {
  buildPoolAccounts,
  formatPoolTime,
  parseChannelStatusReason,
  remainingDays,
} from '../lib/pool-accounts'
import type { PoolAccount, PoolLoginTarget } from '../types'
import { BatchImportDialog } from './batch-import-dialog'
import { PoolAccountQuota } from './pool-account-quota'

type PoolChannelCardProps = {
  channel: Channel
  plugin: PluginIconInput
  canOperate: boolean
  canWriteSensitive: boolean
  canEditStrategy: boolean
  canImport: boolean
  /** The gateway signs in to the plugin's accounts itself, with no browser. */
  canAccountLogin: boolean
  onLogin: (target: PoolLoginTarget) => void
  onDeleted?: () => void
}

type AccountAction = {
  action: 'enable' | 'disable' | 'delete'
  account: PoolAccount
}

function AccountStatusBadge(props: { account: PoolAccount }) {
  const { t } = useTranslation()
  if (props.account.needsLogin) {
    return <StatusBadge variant='warning' label={t('Needs login')} size='sm' />
  }
  if (props.account.status === CHANNEL_STATUS.ENABLED) {
    return <StatusBadge variant='success' label={t('Enabled')} size='sm' />
  }
  if (props.account.status === CHANNEL_STATUS.MANUAL_DISABLED) {
    return (
      <StatusBadge variant='neutral' label={t('Manual Disabled')} size='sm' />
    )
  }
  if (props.account.status === CHANNEL_STATUS.AUTO_DISABLED) {
    return <StatusBadge variant='danger' label={t('Auto Disabled')} size='sm' />
  }
  return <StatusBadge variant='neutral' label={t('Unknown')} size='sm' />
}

/** The subscription end the provider reported for an account, and the days left. */
function AccountSubscription(props: { account: PoolAccount }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const expiresAt = props.account.subscriptionExpiresAt
  if (!expiresAt) return null
  const days = remainingDays(expiresAt)
  let tone = 'text-muted-foreground'
  if (days <= 0) tone = 'text-destructive'
  else if (days <= 7) tone = 'text-warning'
  return (
    <span className={cn('text-xs tabular-nums', tone)}>
      {t('Subscription ends {{time}}', {
        time: formatPoolTime(expiresAt, locale, { year: 'numeric' }),
      })}
      {' · '}
      {days > 0
        ? t('{{count}} days remaining', { count: formatNumber(days, locale) })
        : t('Expired')}
    </span>
  )
}

export function PoolChannelCard(props: PoolChannelCardProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const isMultiKey = props.channel.channel_info?.is_multi_key === true
  const [deleteAccount, setDeleteAccount] = useState<PoolAccount | null>(null)
  const [deletePoolOpen, setDeletePoolOpen] = useState(false)
  const [importOpen, setImportOpen] = useState(false)
  const [manageKeysOpen, setManageKeysOpen] = useState(false)
  const strategy = props.channel.channel_info?.multi_key_mode || 'random'

  const credentialsQuery = useQuery({
    queryKey: poolQueryKeys.credentials(props.channel.id),
    queryFn: () => getPluginCredentials(props.channel.id),
    meta: { errorToast: false },
  })
  const keyStatusQuery = useQuery({
    queryKey: poolQueryKeys.keyStatus(props.channel.id),
    queryFn: () => listMultiKeyStatuses(props.channel.id),
    enabled: isMultiKey,
    meta: { errorToast: false },
  })

  const credentials = credentialsQuery.data
  const keyStatuses = keyStatusQuery.data
  const accounts = useMemo(
    () =>
      buildPoolAccounts({
        channel: props.channel,
        credentials: credentials ?? [],
        keyStatuses: keyStatuses ?? [],
      }),
    [props.channel, credentials, keyStatuses]
  )

  const invalidate = (refetchType: 'active' | 'none' = 'active') => {
    void queryClient.invalidateQueries({
      queryKey: poolQueryKeys.all,
      refetchType,
    })
    void queryClient.invalidateQueries({ queryKey: channelsQueryKeys.lists() })
    void queryClient.invalidateQueries({
      queryKey: channelsQueryKeys.detail(props.channel.id),
    })
  }

  const strategyMutation = useMutation({
    mutationFn: async (mode: ChannelInfo['multi_key_mode']) =>
      requireServerSuccess(
        await updateChannel(props.channel.id, { multi_key_mode: mode })
      ),
    meta: { errorToast: false },
    onSuccess: async () => {
      toast.success(t('Channel updated successfully'))
      void queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.lists(),
      })
      void queryClient.invalidateQueries({
        queryKey: channelsQueryKeys.detail(props.channel.id),
      })
      await queryClient.invalidateQueries({
        queryKey: poolQueryKeys.channels(),
      })
    },
    onError: (error) => handleServerError(error, t('Failed to update channel')),
  })

  const refreshMutation = useMutation({
    mutationFn: async () =>
      requireServerSuccess(await updateChannelBalance(props.channel.id)),
    meta: { errorToast: false },
    onSuccess: () => {
      toast.success(t('Quota refreshed'))
      invalidate()
    },
    onError: (error) => handleServerError(error, t('Failed to refresh quota')),
  })

  const accountMutation = useMutation({
    mutationFn: async (input: AccountAction) => {
      const channelId = props.channel.id
      if (input.action === 'delete') {
        return requireServerSuccess(
          await deleteMultiKey(channelId, input.account.index)
        )
      }
      const enable = input.action === 'enable'
      if (isMultiKey) {
        return requireServerSuccess(
          await (enable
            ? enableMultiKey(channelId, input.account.index)
            : disableMultiKey(channelId, input.account.index))
        )
      }
      return requireServerSuccess(
        await updateChannelStatus(
          channelId,
          enable ? CHANNEL_STATUS.ENABLED : CHANNEL_STATUS.MANUAL_DISABLED
        )
      )
    },
    meta: { errorToast: false },
    onSuccess: (_result, input) => {
      let message = t('Account disabled')
      if (input.action === 'enable') message = t('Account enabled')
      else if (input.action === 'delete') message = t('Account removed')
      toast.success(message)
      setDeleteAccount(null)
      invalidate()
    },
    onError: (error) => handleServerError(error, t('Operation failed')),
  })

  const deletePoolMutation = useMutation({
    mutationFn: async () =>
      requireServerSuccess(await deleteChannel(props.channel.id)),
    meta: { errorToast: false },
    onSuccess: () => {
      toast.success(t('Pool deleted'))
      setDeletePoolOpen(false)
      // A direct link must not reload the channel that was just deleted.
      invalidate(props.onDeleted ? 'none' : 'active')
      props.onDeleted?.()
    },
    onError: (error) => handleServerError(error, t('Delete failed')),
  })

  const loading =
    credentialsQuery.isPending || (isMultiKey && keyStatusQuery.isPending)
  const queryError = credentialsQuery.error ?? keyStatusQuery.error
  const updatedAt = formatPoolTime(props.channel.balance_updated_time, locale)

  let channelStatusBadge = (
    <StatusBadge variant='neutral' label={t('Unknown')} size='sm' />
  )
  if (props.channel.status === CHANNEL_STATUS.ENABLED) {
    channelStatusBadge = (
      <StatusBadge variant='success' label={t('Enabled')} size='sm' />
    )
  } else if (props.channel.status === CHANNEL_STATUS.MANUAL_DISABLED) {
    channelStatusBadge = (
      <StatusBadge variant='neutral' label={t('Disabled')} size='sm' />
    )
  } else if (props.channel.status === CHANNEL_STATUS.AUTO_DISABLED) {
    if (
      parseChannelStatusReason(props.channel.other_info) ===
      'Plugin credential login required'
    ) {
      channelStatusBadge = (
        <StatusBadge variant='warning' label={t('Needs login')} size='sm' />
      )
    } else {
      channelStatusBadge = (
        <StatusBadge variant='danger' label={t('Auto Disabled')} size='sm' />
      )
    }
  }

  let content: ReactNode
  if (loading) {
    content = <LoadingState inline size='sm' />
  } else if (queryError) {
    content = (
      <ErrorState
        title={t('Failed to load accounts')}
        description={getServerErrorMessage(queryError)}
        onRetry={() => {
          void credentialsQuery.refetch()
          if (isMultiKey) void keyStatusQuery.refetch()
        }}
      />
    )
  } else {
    const columns: StaticDataTableColumn<PoolAccount>[] = [
      {
        id: 'account',
        header: t('Account'),
        cell: (account) => (
          <div className='flex min-w-0 flex-col'>
            <span className='truncate font-medium'>{account.label}</span>
            {account.accountId && (
              <span className='text-muted-foreground truncate text-xs'>
                {account.accountId}
              </span>
            )}
          </div>
        ),
      },
      {
        id: 'status',
        header: t('Status'),
        cell: (account) => (
          <div className='flex max-w-56 flex-col gap-1'>
            <AccountStatusBadge account={account} />
            {account.reason && (
              <span className='text-muted-foreground text-xs break-words'>
                {account.reason}
              </span>
            )}
            {account.credentialExpiresAt && (
              <span className='text-muted-foreground text-xs tabular-nums'>
                {t('Credential expires {{time}}', {
                  time: formatPoolTime(account.credentialExpiresAt, locale, {
                    year: 'numeric',
                  }),
                })}
              </span>
            )}
            <AccountSubscription account={account} />
          </div>
        ),
      },
      {
        id: 'quota',
        header: t('Quota'),
        cell: (account) => <PoolAccountQuota account={account} />,
      },
      {
        id: 'actions',
        header: t('Actions'),
        className: 'text-right',
        cell: (account) => {
          const canDelete = isMultiKey && accounts.length > 1
          const busy = accountMutation.isPending
          return (
            <div className='flex flex-wrap items-center justify-end gap-1'>
              <Button
                variant='ghost'
                size='sm'
                disabled={!props.canWriteSensitive}
                onClick={() =>
                  props.onLogin({
                    channelId: props.channel.id,
                    keyIndex: account.index,
                    add: false,
                    server: props.canAccountLogin,
                  })
                }
              >
                <LogIn aria-hidden='true' />
                {t('Log in again')}
              </Button>
              {account.status === CHANNEL_STATUS.ENABLED ? (
                <Button
                  variant='ghost'
                  size='sm'
                  disabled={!props.canOperate || busy}
                  onClick={() =>
                    accountMutation.mutate({ action: 'disable', account })
                  }
                >
                  {t('Disable')}
                </Button>
              ) : (
                <Button
                  variant='ghost'
                  size='sm'
                  disabled={!props.canOperate || busy || account.needsLogin}
                  onClick={() =>
                    accountMutation.mutate({ action: 'enable', account })
                  }
                >
                  {t('Enable')}
                </Button>
              )}
              {canDelete && (
                <Button
                  variant='ghost'
                  size='sm'
                  className='text-destructive'
                  disabled={!props.canWriteSensitive || busy}
                  onClick={() => setDeleteAccount(account)}
                >
                  <Trash2 aria-hidden='true' />
                  {t('Delete')}
                </Button>
              )}
            </div>
          )
        },
      },
    ]
    content = (
      <StaticDataTable
        data={accounts}
        columns={columns}
        getRowKey={(account) => account.index}
        empty={accounts.length === 0}
        emptyContent={
          <span className='text-muted-foreground text-sm'>
            {t(
              'No accounts yet. Add an account to sign in with this provider.'
            )}
          </span>
        }
      />
    )
  }

  return (
    <section className='flex flex-col gap-4 rounded-lg border p-4'>
      <header className='flex flex-wrap items-start justify-between gap-3'>
        <div className='flex min-w-0 flex-col gap-1'>
          <div className='flex min-w-0 items-center gap-2'>
            <PluginIcon plugin={props.plugin} size={20} />
            <h2 className='truncate font-medium'>{props.channel.name}</h2>
            {channelStatusBadge}
          </div>
          <div className='text-muted-foreground flex flex-wrap gap-x-3 gap-y-1 text-xs'>
            <span>
              {t('Group')}: {props.channel.group}
            </span>
            <span>
              {t('Models')}: {props.channel.models || t('None')}
            </span>
            {updatedAt && (
              <span>{t('Updated at {{time}}', { time: updatedAt })}</span>
            )}
          </div>
        </div>
        <div className='flex flex-wrap items-center gap-2'>
          {!isMultiKey && accounts.length === 1 && (
            <Button
              variant='outline'
              size='sm'
              disabled={!props.canWriteSensitive || loading || !!queryError}
              onClick={() =>
                props.onLogin({
                  channelId: props.channel.id,
                  keyIndex: null,
                  add: false,
                  server: props.canAccountLogin,
                })
              }
            >
              <LogIn aria-hidden='true' />
              {t('Switch account')}
            </Button>
          )}
          <Button
            variant='outline'
            size='sm'
            disabled={!props.canWriteSensitive || loading || !!queryError}
            onClick={() =>
              props.onLogin({
                channelId: props.channel.id,
                keyIndex: null,
                add: accounts.length > 0,
                server: props.canAccountLogin,
              })
            }
          >
            <Plus aria-hidden='true' />
            {t('Add account')}
          </Button>
          {props.canImport && (
            <Button
              variant='outline'
              size='sm'
              disabled={!props.canWriteSensitive || loading}
              onClick={() => setImportOpen(true)}
            >
              <Upload aria-hidden='true' />
              {t('Batch import')}
            </Button>
          )}
          <Button
            variant='outline'
            size='sm'
            disabled={!props.canOperate || refreshMutation.isPending}
            onClick={() => refreshMutation.mutate()}
          >
            <RefreshCw aria-hidden='true' />
            {t('Refresh quota')}
          </Button>
          <Button variant='ghost' size='sm' render={<Link to='/channels' />}>
            {t('Channel settings')}
          </Button>
          <Button
            variant='ghost'
            size='sm'
            className='text-destructive'
            disabled={!props.canWriteSensitive}
            onClick={() => setDeletePoolOpen(true)}
          >
            <Trash2 aria-hidden='true' />
            {t('Delete pool')}
          </Button>
        </div>
      </header>

      {isMultiKey && (
        <div className='flex flex-wrap items-center gap-x-3 gap-y-2'>
          <Label htmlFor={`pool-strategy-${props.channel.id}`}>
            {t('Multi-Key Strategy')}
          </Label>
          <NativeSelect
            id={`pool-strategy-${props.channel.id}`}
            size='sm'
            value={strategy}
            disabled={!props.canEditStrategy || strategyMutation.isPending}
            onChange={(event) => {
              const next = event.currentTarget.value
              if (
                next === strategy ||
                (next !== 'random' && next !== 'polling')
              ) {
                return
              }
              strategyMutation.mutate(next)
            }}
          >
            <NativeSelectOption value='random'>
              {t('Random')}
            </NativeSelectOption>
            <NativeSelectOption value='polling'>
              {t('Polling')}
            </NativeSelectOption>
          </NativeSelect>
          <Button
            variant='outline'
            size='sm'
            disabled={!props.canOperate || strategyMutation.isPending}
            onClick={() => setManageKeysOpen(true)}
          >
            {t('Manage Keys')}
          </Button>
          {strategy === 'polling' && (
            <span className='text-warning text-xs'>
              {t(
                'Polling mode requires Redis and memory cache, otherwise performance will be significantly degraded'
              )}
            </span>
          )}
        </div>
      )}
      {content}

      {manageKeysOpen && (
        <MultiKeyManageDialog
          channel={props.channel}
          open={manageKeysOpen}
          onOpenChange={setManageKeysOpen}
          onChange={() =>
            void queryClient.invalidateQueries({ queryKey: poolQueryKeys.all })
          }
        />
      )}
      <ConfirmDialog
        open={deleteAccount !== null}
        onOpenChange={(open) => {
          if (!open) setDeleteAccount(null)
        }}
        title={t('Delete account {{name}}', {
          name: deleteAccount?.label ?? '',
        })}
        desc={t(
          'Delete this signed-in account from the pool? This cannot be undone.'
        )}
        destructive
        isLoading={accountMutation.isPending}
        handleConfirm={() => {
          if (deleteAccount) {
            accountMutation.mutate({ action: 'delete', account: deleteAccount })
          }
        }}
      />
      {props.canImport && (
        <BatchImportDialog
          open={importOpen}
          onOpenChange={setImportOpen}
          channelId={props.channel.id}
          pluginName={props.plugin.name || props.plugin.key}
          pluginKey={props.plugin.key}
          onDone={invalidate}
        />
      )}
      <ConfirmDialog
        open={deletePoolOpen}
        onOpenChange={setDeletePoolOpen}
        title={t('Delete pool {{name}}', { name: props.channel.name })}
        desc={t(
          'Delete this pool channel and all its signed-in accounts? This cannot be undone.'
        )}
        destructive
        isLoading={deletePoolMutation.isPending}
        handleConfirm={() => deletePoolMutation.mutate()}
      />
    </section>
  )
}
