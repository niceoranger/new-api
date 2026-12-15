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
import { Plus } from 'lucide-react'
import { useMemo, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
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

import { listCodexPoolChannels } from './api'
import { CreatePoolDialog } from './components/create-pool-dialog'
import { PoolChannelCard } from './components/pool-channel-card'
import { CODEX_POOL_PLUGIN_KEY, codexPoolQueryKeys } from './constants'
import type { PoolLoginTarget } from './types'

export function CodexPool() {
  const { t } = useTranslation()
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
  const [createOpen, setCreateOpen] = useState(false)
  const [loginTarget, setLoginTarget] = useState<PoolLoginTarget | null>(null)

  const channelsQuery = useQuery({
    queryKey: codexPoolQueryKeys.channels(),
    queryFn: listCodexPoolChannels,
    meta: { errorToast: false },
  })
  const pluginOptionsQuery = useQuery({
    queryKey: ['task-plugin-options'],
    queryFn: getTaskPluginOptions,
    staleTime: 60 * 1000,
    meta: { errorToast: false },
  })
  const plugin = useMemo<PluginIconInput>(() => {
    const option = pluginOptionsQuery.data?.find(
      (item) => item.key === CODEX_POOL_PLUGIN_KEY
    )
    if (option) {
      return {
        key: option.key,
        name: option.name,
        icon: option.icon,
        hasIcon: option.hasIcon,
      }
    }
    return { key: CODEX_POOL_PLUGIN_KEY, name: 'Codex', icon: 'OpenAI' }
  }, [pluginOptionsQuery.data])

  const channels = channelsQuery.data ?? []

  let content: ReactNode
  if (channelsQuery.isPending) {
    content = <LoadingState />
  } else if (channelsQuery.isError) {
    content = (
      <ErrorState
        description={getServerErrorMessage(channelsQuery.error)}
        onRetry={() => void channelsQuery.refetch()}
      />
    )
  } else if (channels.length === 0) {
    let action: ReactNode
    if (canWriteSensitive) {
      action = (
        <Button onClick={() => setCreateOpen(true)}>
          <Plus aria-hidden='true' />
          {t('Create pool')}
        </Button>
      )
    }
    content = (
      <EmptyState
        title={t('No Codex pool yet')}
        description={t(
          'Create a pool channel to sign in ChatGPT accounts and route requests by quota.'
        )}
        action={action}
      />
    )
  } else {
    content = (
      <div className='flex flex-col gap-4'>
        {channels.map((channel) => (
          <PoolChannelCard
            key={channel.id}
            channel={channel}
            plugin={plugin}
            canOperate={canOperate}
            canWriteSensitive={canWriteSensitive}
            onLogin={setLoginTarget}
          />
        ))}
      </div>
    )
  }

  return (
    <>
      <SectionPageLayout fixedContent>
        <SectionPageLayout.Title>{t('Codex pool')}</SectionPageLayout.Title>
        <SectionPageLayout.Description>
          {t('Sign in ChatGPT accounts and route requests by quota.')}
        </SectionPageLayout.Description>
        <SectionPageLayout.Actions>
          {canWriteSensitive && (
            <Button onClick={() => setCreateOpen(true)}>
              <Plus aria-hidden='true' />
              {t('Create pool')}
            </Button>
          )}
        </SectionPageLayout.Actions>
        <SectionPageLayout.Content>{content}</SectionPageLayout.Content>
      </SectionPageLayout>

      <CreatePoolDialog open={createOpen} onOpenChange={setCreateOpen} />
      {loginTarget && (
        <PluginLoginDialog
          open
          onOpenChange={(nextOpen) => {
            if (!nextOpen) setLoginTarget(null)
          }}
          channelId={loginTarget.channelId}
          keyIndex={loginTarget.keyIndex}
          add={loginTarget.add}
          plugin={plugin}
          onDone={() => {
            void queryClient.invalidateQueries({
              queryKey: codexPoolQueryKeys.all,
            })
            void queryClient.invalidateQueries({
              queryKey: channelsQueryKeys.lists(),
            })
          }}
        />
      )}
    </>
  )
}
