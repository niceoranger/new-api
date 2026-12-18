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
import { useQuery } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { RotateCw } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { DataTablePage, useDataTable } from '@/components/data-table'
import { Button, buttonVariants } from '@/components/ui/button'
import { useStatus } from '@/hooks/use-status'
import { ROLE } from '@/lib/roles'
import { createServerError } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { DEFAULT_LOGS_DATA } from '../constants'
import type { UsageLog } from '../data/schema'
import { fetchLogsByCategory } from '../lib/utils'
import { useCommonLogsColumns } from './columns/common-logs-columns'
import { UserInfoDialog } from './dialogs/user-info-dialog'
import { LogsFilterInput, LogsFilterToolbar } from './logs-filter-toolbar'
import { UsageLogsMobileList } from './usage-logs-mobile-card'
import {
  UsageLogsProvider,
  useLogsViewScope,
  useUsageLogsContext,
} from './usage-logs-provider'

interface DashboardUsageLogsProps {
  startTime: number
  endTime: number
  username?: string
}

const emptyFilters = { model: '', token: '', group: '' }
const firstPage = { pageIndex: 0, pageSize: 10 }

export function DashboardUsageLogs(props: DashboardUsageLogsProps) {
  const userId = useAuthStore((state) => state.auth.user?.id)
  const role = useAuthStore((state) => state.auth.user?.role)
  const sessionId = useAuthStore((state) => state.auth.session?.sid)
  if (userId == null || !role || role < ROLE.USER) return null

  // Reset drafts and open dialogs as well as the query when the viewer changes.
  const viewer = `${userId}:${role}:${sessionId ?? ''}`
  return (
    <UsageLogsProvider key={viewer}>
      <DashboardLogTable {...props} viewer={viewer} />
    </UsageLogsProvider>
  )
}

function DashboardLogTable(
  props: DashboardUsageLogsProps & { viewer: string }
) {
  const { t } = useTranslation()
  const { status } = useStatus()
  const { isAdminView, isRootView } = useLogsViewScope()
  const { selectedUserId, userInfoDialogOpen, setUserInfoDialogOpen } =
    useUsageLogsContext()
  const [pagination, setPagination] = useState(firstPage)
  const [filters, setFilters] = useState(emptyFilters)
  const [draft, setDraft] = useState(emptyFilters)
  const search = {
    type: ['2'],
    startTime: props.startTime,
    endTime: props.endTime,
    username: isAdminView ? props.username?.trim() || undefined : undefined,
    model: filters.model || undefined,
    token: filters.token || undefined,
    group: filters.group || undefined,
  }
  const logs = useQuery({
    queryKey: ['dashboard-usage-logs', props.viewer, search, pagination],
    queryFn: async () => {
      const result = await fetchLogsByCategory({
        logCategory: 'common',
        isAdmin: isAdminView,
        page: pagination.pageIndex + 1,
        pageSize: pagination.pageSize,
        searchParams: search,
        columnFilters: [],
      })
      if (!result.success) {
        throw createServerError(result, t('Failed to load logs'))
      }
      return result.data ?? DEFAULT_LOGS_DATA
    },
  })

  const commonColumns = useCommonLogsColumns(isAdminView, isRootView)
  // Channel affinity actions belong to the full logs page.
  const columns = useMemo(
    () => commonColumns.filter((column) => column.id !== 'channel'),
    [commonColumns]
  )
  const { table } = useDataTable({
    columns,
    data: (logs.data?.items ?? DEFAULT_LOGS_DATA.items) as UsageLog[],
    getRowId: (log) => `${log.id}:${log.request_id}`,
    pagination,
    onPaginationChange: setPagination,
    manualFiltering: true,
    manualPagination: true,
    totalCount: logs.data?.total ?? 0,
    enableRowSelection: false,
  })

  function apply(next: typeof emptyFilters) {
    setFilters({
      model: next.model.trim(),
      token: next.token.trim(),
      group: next.group.trim(),
    })
    setPagination(firstPage)
  }

  const labels = {
    model: t('Model Name'),
    token: t('Token Name'),
    group: t('Group'),
  }
  const emptyTitle = logs.isError
    ? t('Failed to load logs')
    : t('No Logs Found')
  return (
    <section
      className='min-w-0'
      aria-label={t('Usage Logs')}
      aria-busy={logs.isFetching}
    >
      <DataTablePage
        table={table}
        columns={columns}
        isLoading={logs.isLoading}
        isFetching={logs.isFetching}
        emptyTitle={emptyTitle}
        fixedHeight={false}
        paginationInFooter={false}
        compactPagination
        getColumnClassName={() => 'py-2'}
        mobile={
          <UsageLogsMobileList
            table={table}
            logCategory='common'
            isLoading={logs.isLoading}
            emptyTitle={emptyTitle}
            emptyDescription=''
          />
        }
        toolbar={
          <LogsFilterToolbar
            table={table}
            stats={<h2 className='text-sm font-semibold'>{t('Usage Logs')}</h2>}
            primaryFilters={(['model', 'token', 'group'] as const).map(
              (field) => (
                <LogsFilterInput
                  key={field}
                  aria-label={labels[field]}
                  placeholder={labels[field]}
                  value={draft[field]}
                  onChange={(event) =>
                    setDraft({ ...draft, [field]: event.target.value })
                  }
                  onKeyDown={(event) => {
                    if (
                      event.key === 'Enter' &&
                      !event.nativeEvent.isComposing
                    ) {
                      apply(draft)
                    }
                  }}
                />
              )
            )}
            hasActiveFilters={
              Object.values(draft).some(Boolean) ||
              Object.values(filters).some(Boolean)
            }
            onSearch={() => apply(draft)}
            searchLoading={logs.isFetching}
            onReset={() => {
              setDraft(emptyFilters)
              apply(emptyFilters)
            }}
            actionStart={
              <Button
                size='icon'
                variant='outline'
                aria-label={t('Refresh')}
                onClick={() => void logs.refetch()}
                disabled={logs.isFetching}
              >
                <RotateCw aria-hidden='true' />
              </Button>
            }
            actionEnd={
              <Link
                className={buttonVariants({ variant: 'outline' })}
                to='/usage-logs/$section'
                params={{ section: 'common' }}
                search={search}
              >
                {isAdminView || status?.log_export_enabled !== false
                  ? t('Log search and export')
                  : t('View logs')}
              </Link>
            }
          />
        }
      />
      {isAdminView && userInfoDialogOpen && (
        <UserInfoDialog
          userId={selectedUserId}
          open
          onOpenChange={setUserInfoDialogOpen}
        />
      )}
    </section>
  )
}
