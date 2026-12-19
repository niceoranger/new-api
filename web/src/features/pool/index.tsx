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
import { useQuery, useQueryClient } from '@tanstack/react-query'
import { getRouteApi, Link } from '@tanstack/react-router'
import { Plus } from 'lucide-react'
import { useMemo, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Button, buttonVariants } from '@/components/ui/button'
import { getTaskPluginOptions } from '@/features/channels/api'
import { PluginLoginDialog } from '@/features/channels/components/dialogs/plugin-login-dialog'
import { channelsQueryKeys } from '@/features/channels/lib'
import type { PluginIconInput } from '@/features/task-plugins/lib/plugin-icon'
import {
  ADMIN_PERMISSION_ACTIONS,
  ADMIN_PERMISSION_RESOURCES,
  hasPermission,
} from '@/lib/admin-permissions'
import { getServerErrorMessage } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { listPoolChannels } from './api'
import { CreatePoolDialog } from './components/create-pool-dialog'
import { PoolChannelCard } from './components/pool-channel-card'
import { poolQueryKeys } from './constants'
import { poolChannelPluginKey } from './lib/pool-accounts'
import type { PoolLoginTarget } from './types'

const route = getRouteApi('/_authenticated/pool/')

export function PoolPage() {
  const { t } = useTranslation()
  const { channelId } = route.useSearch()
  const navigate = route.useNavigate()
  const queryClient = useQueryClient()
  const currentUser = useAuthStore((state) => state.auth.user)
  const canOperate = hasPermission(
    currentUser,
    ADMIN_PERMISSION_RESOURCES.CHANNEL,
    ADMIN_PERMISSION_ACTIONS.OPERATE
  )
  const canWriteSensitive = hasPermission(
    currentUser,
    ADMIN_PERMISSION_RESOURCES.CHANNEL,
    ADMIN_PERMISSION_ACTIONS.SENSITIVE_WRITE
  )
  const canEditStrategy =
    canWriteSensitive &&
    hasPermission(
      currentUser,
      ADMIN_PERMISSION_RESOURCES.CHANNEL,
      ADMIN_PERMISSION_ACTIONS.WRITE
    )
  const [createOpen, setCreateOpen] = useState(false)
  const [loginTarget, setLoginTarget] = useState<PoolLoginTarget | null>(null)

  const channelsQuery = useQuery({
    queryKey: poolQueryKeys.channels(channelId),
    queryFn: () => listPoolChannels(channelId),
    meta: { errorToast: false },
  })
  const pluginOptionsQuery = useQuery({
    queryKey: ['task-plugin-options'],
    queryFn: getTaskPluginOptions,
    staleTime: 60 * 1000,
    meta: { errorToast: false },
  })
  const loginPlugins = useMemo(
    () =>
      (pluginOptionsQuery.data ?? []).filter((option) => option.login === true),
    [pluginOptionsQuery.data]
  )
  const pluginByKey = useMemo(
    () =>
      new Map(
        (pluginOptionsQuery.data ?? []).map((option) => [option.key, option])
      ),
    [pluginOptionsQuery.data]
  )
  const loginPluginKeys = useMemo(
    () => new Set(loginPlugins.map((option) => option.key)),
    [loginPlugins]
  )
  const channels = useMemo(
    () =>
      (channelsQuery.data ?? []).filter((channel) => {
        const key = poolChannelPluginKey(channel)
        return !!key && loginPluginKeys.has(key)
      }),
    [channelsQuery.data, loginPluginKeys]
  )

  let content: ReactNode
  if (channelsQuery.isPending || pluginOptionsQuery.isPending) {
    content = <LoadingState />
  } else if (channelsQuery.isError || pluginOptionsQuery.isError) {
    content = (
      <ErrorState
        description={getServerErrorMessage(
          channelsQuery.error ?? pluginOptionsQuery.error
        )}
        onRetry={() => {
          void channelsQuery.refetch()
          void pluginOptionsQuery.refetch()
        }}
      />
    )
  } else if (channels.length === 0 && channelId !== undefined) {
    content = <EmptyState title={t('Pool not found')} />
  } else if (channels.length === 0) {
    let action: ReactNode
    if (canWriteSensitive && loginPlugins.length > 0) {
      action = (
        <Button onClick={() => setCreateOpen(true)}>
          <Plus aria-hidden='true' />
          {t('Create pool')}
        </Button>
      )
    }
    content = (
      <EmptyState
        title={t('No pool yet')}
        description={t(
          'Create a pool channel to sign in provider accounts and route requests by quota.'
        )}
        action={action}
      />
    )
  } else {
    content = (
      <div className='flex flex-col gap-4'>
        {channels.map((channel) => {
          const pluginKey = poolChannelPluginKey(channel) ?? ''
          const option = pluginByKey.get(pluginKey)
          const plugin: PluginIconInput = option ?? {
            key: pluginKey,
            name: pluginKey,
          }
          return (
            <PoolChannelCard
              key={channel.id}
              channel={channel}
              plugin={plugin}
              canOperate={canOperate}
              canWriteSensitive={canWriteSensitive}
              canEditStrategy={canEditStrategy}
              canImport={option?.import === true}
              canAccountLogin={option?.account_login === true}
              onLogin={setLoginTarget}
              onDeleted={
                channelId === undefined
                  ? undefined
                  : () =>
                      void navigate({ to: '/pool', search: {}, replace: true })
              }
            />
          )
        })}
      </div>
    )
  }

  const loginChannel = loginTarget
    ? channels.find((channel) => channel.id === loginTarget.channelId)
    : undefined
  const loginPluginKey = loginChannel
    ? (poolChannelPluginKey(loginChannel) ?? 'pool')
    : 'pool'

  return (
    <>
      <SectionPageLayout>
        <SectionPageLayout.Title>{t('Account pool')}</SectionPageLayout.Title>
        <SectionPageLayout.Description>
          {t('Sign in provider accounts and route requests by quota.')}
        </SectionPageLayout.Description>
        <SectionPageLayout.Actions>
          {channelId !== undefined && (
            <Link
              to='/pool'
              search={{}}
              className={buttonVariants({ variant: 'outline' })}
            >
              {t('View all pools')}
            </Link>
          )}
          {channelId === undefined &&
            canWriteSensitive &&
            loginPlugins.length > 0 && (
              <Button onClick={() => setCreateOpen(true)}>
                <Plus aria-hidden='true' />
                {t('Create pool')}
              </Button>
            )}
        </SectionPageLayout.Actions>
        <SectionPageLayout.Content>{content}</SectionPageLayout.Content>
      </SectionPageLayout>

      <CreatePoolDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        providers={loginPlugins}
      />
      {loginTarget && (
        <PluginLoginDialog
          open
          onOpenChange={(nextOpen) => {
            if (!nextOpen) setLoginTarget(null)
          }}
          channelId={loginTarget.channelId}
          keyIndex={loginTarget.keyIndex}
          add={loginTarget.add}
          server={loginTarget.server}
          description={
            loginTarget.server
              ? t(
                  'The account is signed in from this server, which keeps its password and 2FA secret to sign in again.'
                )
              : undefined
          }
          plugin={
            pluginByKey.get(loginPluginKey) ?? {
              key: loginPluginKey,
              name: loginPluginKey,
            }
          }
          onDone={() => {
            void queryClient.invalidateQueries({
              queryKey: poolQueryKeys.all,
            })
            void queryClient.invalidateQueries({
              queryKey: channelsQueryKeys.lists(),
            })
            void queryClient.invalidateQueries({
              queryKey: channelsQueryKeys.detail(loginTarget.channelId),
            })
          }}
        />
      )}
    </>
  )
}
