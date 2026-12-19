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
import { TruncatedCell } from '@/components/data-table'
import { Avatar, AvatarFallback } from '@/components/ui/avatar'
import { Button } from '@/components/ui/button'
import { getUserAvatarFallback, getUserAvatarStyle } from '@/lib/avatar'
import { cn } from '@/lib/utils'

import type { UsageLog } from '../data/schema'
import { formatModelName, parseLogOther } from '../lib/format'
import { isDisplayableLogType } from '../lib/utils'
import type { LogOtherData } from '../types'
import { ModelBadge } from './model-badge'
import { RequestPluginLogMarker } from './request-plugin-record'
import { useUsageLogsContext } from './usage-logs-provider'

export function LogUserCell(props: { log: UsageLog }) {
  const { sensitiveVisible, setSelectedUserId, setUserInfoDialogOpen } =
    useUsageLogsContext()
  const log = props.log
  if (!log.username) return null

  return (
    <Button
      variant='ghost'
      className='h-auto gap-1.5 p-0 text-left'
      onClick={(event) => {
        event.stopPropagation()
        setSelectedUserId(log.user_id)
        setUserInfoDialogOpen(true)
      }}
    >
      <Avatar className='ring-border/60 size-6 ring-1 max-sm:hidden'>
        <AvatarFallback
          className={cn(
            'text-[11px] font-semibold',
            !sensitiveVisible && 'bg-muted text-muted-foreground'
          )}
          style={
            sensitiveVisible ? getUserAvatarStyle(log.username) : undefined
          }
        >
          {sensitiveVisible ? getUserAvatarFallback(log.username) : '•'}
        </AvatarFallback>
      </Avatar>
      <TruncatedCell className='text-muted-foreground max-w-[100px] text-sm hover:underline'>
        {sensitiveVisible ? log.username : '••••'}
      </TruncatedCell>
    </Button>
  )
}

export function LogModelCell(props: {
  log: UsageLog
  other?: LogOtherData | null
  wrapText?: boolean
}) {
  if (!isDisplayableLogType(props.log.type)) return null
  const other =
    props.other === undefined ? parseLogOther(props.log.other) : props.other
  const modelInfo = formatModelName(props.log, other)
  return (
    <div
      className={cn(
        'flex w-fit flex-col gap-0.5',
        props.wrapText && 'min-w-36 max-w-48'
      )}
    >
      <ModelBadge
        modelName={modelInfo.name}
        actualModel={modelInfo.actualModel}
        responseModel={modelInfo.responseModel}
        wrapText={props.wrapText}
      />
      {other?.request_plugins?.length ? (
        <RequestPluginLogMarker items={other.request_plugins} />
      ) : null}
    </div>
  )
}
