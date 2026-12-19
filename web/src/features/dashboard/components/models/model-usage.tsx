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
import { ChartNoAxesCombined, ChevronDown } from 'lucide-react'
import { lazy, Suspense, useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { Skeleton } from '@/components/ui/skeleton'
import {
  getFlowQuotaDates,
  getModelUsageSummary,
  getUserQuotaDates,
} from '@/features/dashboard/api'
import { DEFAULT_TIME_GRANULARITY } from '@/features/dashboard/constants'
import {
  buildQueryParams,
  getDefaultDays,
} from '@/features/dashboard/lib/filters'
import { groupUsageWeeks } from '@/features/dashboard/lib/usage-breakdown'
import type {
  DashboardChartPreferences,
  DashboardFilters,
} from '@/features/dashboard/types'
import { useIsSidebarModuleVisible } from '@/hooks/use-sidebar-config'
import { ROLE } from '@/lib/roles'
import { requireServerSuccess } from '@/lib/server-error-message'
import { computeTimeRange } from '@/lib/time'
import { useAuthStore } from '@/stores/auth-store'

import { LogStatCards } from './log-stat-cards'
import { TokenTrend } from './token-trend'
import { UsageDistribution } from './usage-distribution'
import { UsageRangeBar } from './usage-range-bar'

const ModelCharts = lazy(() =>
  import('./model-charts').then((m) => ({ default: m.ModelCharts }))
)
const ConsumptionDistributionChart = lazy(() =>
  import('./consumption-distribution-chart').then((m) => ({
    default: m.ConsumptionDistributionChart,
  }))
)
const DashboardUsageLogs = lazy(() =>
  import('@/features/usage-logs/components/dashboard-usage-logs').then((m) => ({
    default: m.DashboardUsageLogs,
  }))
)

interface ModelUsageProps {
  filters: DashboardFilters
  preferences: DashboardChartPreferences
  onFilterChange: (filters: DashboardFilters) => void
}

export function ModelUsage(props: ModelUsageProps) {
  const { t } = useTranslation()
  const user = useAuthStore((state) => state.auth.user)
  const isAdmin = (user?.role ?? 0) >= ROLE.ADMIN
  const showLogs = useIsSidebarModuleVisible('/usage-logs/common')
  const granularity = props.filters.time_granularity ?? DEFAULT_TIME_GRANULARITY
  const params = useMemo(() => {
    const timeRange = computeTimeRange(
      getDefaultDays(props.filters.time_granularity),
      props.filters.start_timestamp,
      props.filters.end_timestamp
    )
    return buildQueryParams(timeRange, {
      ...props.filters,
      username: isAdmin
        ? props.filters.username?.trim() || undefined
        : undefined,
    })
  }, [props.filters, isAdmin])
  const { start_timestamp: start, end_timestamp: end, username } = params
  const scope = [user?.id, user?.role, params]
  const usage = useQuery({
    queryKey: ['dashboard', 'model-usage', ...scope],
    queryFn: async () =>
      requireServerSuccess(await getUserQuotaDates(params, isAdmin)).data ?? [],
    staleTime: 60_000,
  })
  const summary = useQuery({
    queryKey: [
      'dashboard',
      'model-summary',
      user?.id,
      isAdmin,
      start,
      end,
      username,
    ],
    queryFn: async ({ signal }) =>
      requireServerSuccess(
        await getModelUsageSummary(
          { start_timestamp: start, end_timestamp: end, username },
          isAdmin,
          signal
        )
      ).data,
    staleTime: 60_000,
    meta: { errorToast: false },
  })
  const flow = useQuery({
    queryKey: ['dashboard', 'usage-breakdown', ...scope],
    queryFn: async () =>
      requireServerSuccess(await getFlowQuotaDates(params, isAdmin)).data ?? [],
    staleTime: 60_000,
  })
  const data = useMemo(() => {
    const rows = usage.data ?? []
    return granularity === 'week' ? groupUsageWeeks(rows, start) : rows
  }, [usage.data, granularity, start])
  const flowRows = flow.data ?? []
  const charts = { data, timeGranularity: granularity }

  return (
    <div className='@container min-w-0 space-y-3 sm:space-y-4'>
      <LogStatCards
        data={data}
        summary={summary.data}
        minutes={(end - start) / 60}
        loading={summary.isLoading || (!summary.data && usage.isLoading)}
        failed={!summary.data && usage.isError}
      />
      <UsageRangeBar
        filters={props.filters}
        start={start}
        end={end}
        onFilterChange={props.onFilterChange}
      />
      <div className='grid min-w-0 gap-3 sm:gap-4 @5xl:grid-cols-2'>
        {usage.isError ? (
          <ErrorState
            title={t('Loading failed')}
            className='bg-card rounded-xl border'
            onRetry={() => void usage.refetch()}
          />
        ) : (
          <UsageDistribution
            dimension='model'
            rows={data}
            loading={usage.isLoading}
          />
        )}
        {flow.isError ? (
          <ErrorState
            title={t('Loading failed')}
            className='bg-card rounded-xl border'
            onRetry={() => void flow.refetch()}
          />
        ) : (
          <>
            <UsageDistribution
              dimension='group'
              rows={flowRows}
              loading={flow.isLoading}
            />
            <UsageDistribution
              dimension={isAdmin ? 'channel' : 'token'}
              rows={flowRows}
              loading={flow.isLoading}
            />
          </>
        )}
        {!usage.isError && (
          <TokenTrend
            rows={data}
            granularity={granularity}
            loading={usage.isLoading}
          />
        )}
      </div>
      {data.length > 0 && (
        <Collapsible className='bg-card rounded-xl border shadow-xs'>
          <CollapsibleTrigger
            render={
              <Button
                variant='ghost'
                className='group h-11 w-full justify-start px-4'
              />
            }
          >
            <ChartNoAxesCombined aria-hidden />
            {t('Quota Distribution')} · {t('Model Call Analytics')}
            <ChevronDown
              aria-hidden
              className='ml-auto transition-transform group-aria-expanded:rotate-180'
            />
          </CollapsibleTrigger>
          <CollapsibleContent className='grid gap-3 p-3 pt-0 @6xl:grid-cols-2'>
            <Suspense fallback={<Skeleton className='h-80' />}>
              <ConsumptionDistributionChart
                {...charts}
                defaultChartType={
                  props.preferences.consumptionDistributionChart
                }
              />
              <ModelCharts
                {...charts}
                defaultChartTab={props.preferences.modelAnalyticsChart}
              />
            </Suspense>
          </CollapsibleContent>
        </Collapsible>
      )}
      {showLogs && (
        <Suspense fallback={<Skeleton className='h-64' />}>
          <DashboardUsageLogs
            key={`${user?.id}:${user?.role}:${start}:${end}:${username ?? ''}`}
            startTime={start * 1000}
            endTime={end * 1000}
            username={username}
          />
        </Suspense>
      )}
    </div>
  )
}
