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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { DataTablePage, useDataTable } from '@/components/data-table'
import { Button, buttonVariants } from '@/components/ui/button'
import { useStatus } from '@/hooks/use-status'
import { ROLE } from '@/lib/roles'
import { createServerError } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { DEFAULT_LOGS_DATA } from '../constants'
import type { UsageLog } from '../data/schema'
import { parseLogOther } from '../lib/format'
import { fetchLogsByCategory } from '../lib/utils'
import {
  useDashboardLogsColumns,
  type DashboardLog,
} from './columns/dashboard-logs-columns'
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
const emptyRows: DashboardLog[] = []

function dashboardColumnClassName(id: string, kind: 'header' | 'cell') {
  if (id === 'content') return 'w-px px-0'
  if (kind === 'header') return 'text-muted-foreground h-11 px-3 !text-xs'
  if (id === 'quota') return 'w-px py-3 pr-0 pl-3'
  if (id === 'token_name') {
    return 'border-r p-3 dark:bg-slate-900 dark:group-hover:bg-slate-800'
  }
  return 'p-3'
}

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
      const data = result.data ?? DEFAULT_LOGS_DATA
      const records = (data.items ?? []) as UsageLog[]
      const items = records.map((log) => ({
        ...log,
        metadata: parseLogOther(log.other),
      }))
      return { items, total: data.total }
    },
  })

  const columns = useDashboardLogsColumns(isAdminView, isRootView)
  const { table } = useDataTable<DashboardLog>({
    columns,
    data: logs.data?.items ?? emptyRows,
    enableSorting: true,
    withSortedRowModel: true,
    initialSorting: [{ id: 'created_at', desc: true }],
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
        getColumnClassName={dashboardColumnClassName}
        tableHeaderClassName='[background-color:var(--table-header)]'
        tableClassName='bg-card dark:bg-background dark:[--table-header:var(--color-slate-800)] [&_tbody>tr:hover]:bg-blue-500/5 dark:[&_tbody>tr:hover]:bg-slate-800'
        mobile={
          <UsageLogsMobileList
            table={table}
            logCategory='common'
            dashboard
            isLoading={logs.isLoading}
            emptyTitle={emptyTitle}
            emptyDescription=''
          />
        }
        toolbar={
          <LogsFilterToolbar
            table={table}
            stats={
              <div className='flex flex-wrap items-baseline gap-x-3 gap-y-1'>
                <h2 className='text-sm font-semibold'>{t('Usage Logs')}</h2>
                {table.getPageCount() > 1 && (
                  <span className='text-muted-foreground hidden text-xs sm:inline'>
                    {t('Sorting applies to this page only')}
                  </span>
                )}
              </div>
            }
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
