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
import type { ColumnDef } from '@tanstack/react-table'
import { Info } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { TruncatedCell } from '@/components/data-table'
import { GroupBadge } from '@/components/group-badge'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { formatTimestampToDate } from '@/lib/format'
import { useSystemConfigStore } from '@/stores/system-config-store'

import type { UsageLog } from '../../data/schema'
import {
  formatRatioCompact,
  getGroupRatio,
  isViolationFeeLog,
  logTokenName,
} from '../../lib/format'
import { isPerCallBilling } from '../../lib/utils'
import type { LogOtherData } from '../../types'
import { DashboardTokenCell } from '../dashboard-token-cell'
import { DetailsDialog } from '../dialogs/details-dialog'
import { LogCostDisplay } from '../log-cost-display'
import { LogModelCell, LogUserCell } from '../log-identity-cells'
import { StreamTpsCell, TimingMetricsCell } from '../timing-metrics-cell'
import { useUsageLogsContext } from '../usage-logs-provider'

export type DashboardLog = UsageLog & { metadata: LogOtherData | null }

export function useDashboardLogsColumns(isAdmin: boolean, isRoot: boolean) {
  const { t } = useTranslation()
  const { sensitiveVisible } = useUsageLogsContext()
  const currency = useSystemConfigStore((state) => state.config.currency)
  return useMemo(() => {
    const columns: ColumnDef<DashboardLog>[] = [
      {
        accessorKey: 'token_name',
        header: t('API Key'),
        meta: { pinned: 'left' },
        cell: ({ row }) => {
          const name = logTokenName(row.original, t)
          if (!name) return '—'
          if (!sensitiveVisible) return '••••'
          return (
            <CopyButton
              value={row.original.token_name}
              aria-label={`${t('API Key')}: ${name}`}
              tooltip={name}
              iconClassName='hidden'
              size='sm'
              className='max-w-32 justify-start px-0'
            >
              <span className='truncate'>{name}</span>
            </CopyButton>
          )
        },
      },
    ]
    if (isAdmin) {
      columns.push({
        id: 'user',
        accessorKey: 'username',
        header: t('User'),
        cell: ({ row }) => <LogUserCell log={row.original} />,
      })
    }
    columns.push(
      {
        accessorKey: 'model_name',
        header: t('Model'),
        enableSorting: true,
        cell: ({ row }) => (
          <LogModelCell
            log={row.original}
            other={row.original.metadata}
            wrapText
          />
        ),
      },
      {
        id: 'reasoning_effort',
        accessorFn: (log) => log.metadata?.reasoning_effort,
        header: t('Reasoning Effort'),
        cell: ({ getValue }) => (
          <TruncatedCell className='max-w-24 capitalize'>
            {getValue<string>() || '—'}
          </TruncatedCell>
        ),
      },
      {
        id: 'request_path',
        accessorFn: (log) => log.metadata?.request_path,
        header: t('Endpoint'),
        cell: ({ getValue }) => (
          <TruncatedCell
            className='text-muted-foreground max-w-48'
            tabIndex={0}
          >
            {getValue<string>() || '—'}
          </TruncatedCell>
        ),
      },
      {
        accessorKey: 'ip',
        header: t('IP'),
        cell: ({ row }) => {
          if (!row.original.ip) return '—'
          if (!sensitiveVisible) return '••••'
          return (
            <TruncatedCell
              className='text-muted-foreground max-w-36'
              tabIndex={0}
            >
              {row.original.ip}
            </TruncatedCell>
          )
        },
      },
      {
        accessorKey: 'group',
        header: t('Group'),
        cell: ({ row }) => {
          const { group, metadata } = row.original
          const name = group || metadata?.group
          const ratio = getGroupRatio(metadata)
          if (!name && ratio == null) return '—'
          if (!sensitiveVisible) return '••••'
          return (
            <div className='flex max-w-48 flex-col items-start gap-1'>
              {name && (
                <GroupBadge
                  group={name}
                  className='h-6 rounded bg-indigo-500/15 px-2 !text-xs text-indigo-800 dark:text-indigo-200'
                />
              )}
              {ratio != null && (
                <span className='text-muted-foreground !text-xs'>
                  {formatRatioCompact(ratio)}×
                </span>
              )}
            </div>
          )
        },
      },
      {
        accessorKey: 'is_stream',
        header: t('Type'),
        cell: ({ row }) => (
          <StreamTpsCell
            typeOnly
            isStream={row.original.is_stream}
            isTask={row.original.metadata?.is_task}
            isSyncTask={row.original.metadata?.task_sync}
            streamStatus={row.original.metadata?.stream_status}
          />
        ),
      },
      {
        id: 'billing_mode',
        accessorFn: (log) =>
          log.metadata?.billing_unit ?? log.metadata?.billing_mode,
        header: t('Billing Mode'),
        cell: ({ row }) => {
          const other = row.original.metadata
          if (isViolationFeeLog(other)) {
            return (
              <StatusBadge
                copyable={false}
                variant='danger'
                label={t('Violation Fee')}
              />
            )
          }
          let label: string
          if (other?.billing_unit === 'request') {
            label = t('Per-request')
          } else if (other?.billing_unit === 'token') {
            label = t('Metered')
          } else if (other?.billing_mode === 'tiered_expr') {
            label = t('Dynamic Pricing')
          } else if (isPerCallBilling(other?.model_price)) {
            label = t('Per-request')
          } else if (other?.model_ratio != null) {
            label = t('Metered')
          } else {
            return <span className='text-muted-foreground'>—</span>
          }

          return (
            <StatusBadge
              label={label}
              copyable={false}
              className='h-6 rounded bg-sky-500/10 px-2 !text-xs text-sky-800 dark:text-sky-300'
            />
          )
        },
      },
      {
        accessorKey: 'prompt_tokens',
        header: t('Tokens', { context: 'usage' }),
        cell: ({ row }) => (
          <DashboardTokenCell
            log={row.original}
            other={row.original.metadata}
          />
        ),
      },
      {
        accessorKey: 'quota',
        header: t('Cost'),
        cell: ({ row }) => (
          <div className='flex flex-col items-start gap-1'>
            <LogCostDisplay
              plain
              quota={row.original.quota}
              other={row.original.metadata}
            />
            {isAdmin && row.original.metadata?.admin_info?.quota_saturation && (
              <StatusBadge
                variant='danger'
                label={t('Quota clamped')}
                copyable={false}
              />
            )}
          </div>
        ),
      },
      {
        id: 'content',
        header: () => <span className='sr-only'>{t('Details')}</span>,
        enableHiding: false,
        cell: function DetailsCell({ row }) {
          const [open, setOpen] = useState(false)
          return (
            <>
              <Button
                variant='ghost'
                size='icon-xs'
                className='text-muted-foreground max-sm:justify-start max-sm:gap-1.5'
                aria-label={t('View details')}
                title={t('View details')}
                aria-haspopup='dialog'
                onClick={() => setOpen(true)}
              >
                <Info aria-hidden className='size-3.5' />
                <span className='sm:sr-only'>{t('View details')}</span>
              </Button>
              {open && (
                <DetailsDialog
                  log={row.original}
                  isAdmin={isAdmin}
                  isRoot={isRoot}
                  open
                  onOpenChange={setOpen}
                />
              )}
            </>
          )
        },
      },
      {
        accessorKey: 'use_time',
        header: t('Latency'),
        cell: ({ row }) => (
          <TimingMetricsCell
            showThroughput
            useTimeSec={row.original.use_time}
            completionTokens={row.original.completion_tokens}
            frtMs={row.original.metadata?.frt}
            isStream={row.original.is_stream}
          />
        ),
      },
      {
        accessorKey: 'created_at',
        header: t('Time'),
        enableHiding: false,
        enableSorting: true,
        cell: ({ row }) => (
          <span className='text-muted-foreground'>
            {formatTimestampToDate(row.original.created_at)}
          </span>
        ),
      }
    )
    return columns.map((column) => ({ enableSorting: false, ...column }))
    // LogCostDisplay reads the active currency while rendering.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [t, isAdmin, isRoot, sensitiveVisible, currency])
}
