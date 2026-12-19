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
import { AlertTriangle } from 'lucide-react'
import { useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { Alert, AlertDescription } from '@/components/ui/alert'
import { getPerfMetricsSummary } from '@/features/performance-metrics/api'
import { usePricingData } from '@/features/pricing/hooks'
import { requireServerSuccess } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

import { getChannelStatus } from './api'
import { AvailabilityHeatmapCard } from './components/AvailabilityHeatmapCard'
import { StatusDetailCard } from './components/StatusDetailCard'
import { StatusHeaderCard } from './components/StatusHeaderCard'
import { SummaryKpiGrid } from './components/SummaryKpiGrid'
import {
  buildChannelMonitorRows,
  buildModelMonitorRows,
  computeStatusSummary,
  filterChannelRows,
  filterModelRows,
  getTimeRangeSpec,
} from './lib/monitor'
import type {
  DetailQuickFilter,
  GroupOption,
  HealthFilter,
  MonitorSubject,
  SortOption,
  TimeRangeHours,
} from './types'

const REFETCH_INTERVAL_MS = 60_000
const DETAIL_PAGE_SIZE = 40

export function ChannelStatus() {
  const { t } = useTranslation()
  const userGroup = useAuthStore((state) => state.auth.user?.group)
  const ownGroup = (userGroup ?? '').trim() || 'default'

  const [mountNowSec] = useState(() => Math.floor(Date.now() / 1000))
  const [groupOverride, setGroupOverride] = useState<string | null>(null)
  const [hours, setHours] = useState<TimeRangeHours>(24)
  const [health, setHealth] = useState<HealthFilter>('all')
  const [vendor, setVendor] = useState<string>('all')
  const [sort, setSort] = useState<SortOption>('default')
  const [search, setSearch] = useState<string>('')
  const [matrixSubjectOverride, setMatrixSubjectOverride] =
    useState<MonitorSubject | null>(null)
  const [detailSubjectOverride, setDetailSubjectOverride] =
    useState<MonitorSubject | null>(null)
  const [detailQuickFilter, setDetailQuickFilter] =
    useState<DetailQuickFilter>('all')
  const [heatmapExpanded, setHeatmapExpanded] = useState(false)
  const [detailVisibleLimit, setDetailVisibleLimit] = useState(DETAIL_PAGE_SIZE)

  const pricing = usePricingData()

  const groupOptions = useMemo<GroupOption[]>(() => {
    const entries = Object.entries(pricing.usableGroup).filter(
      ([key]) => key.trim() !== ''
    )
    const map = new Map<string, GroupOption>()
    map.set(ownGroup, { value: ownGroup, label: ownGroup, description: '' })
    for (const [key, description] of entries) {
      map.set(key, {
        value: key,
        label: key,
        description: typeof description === 'string' ? description : '',
      })
    }
    return [...map.values()]
  }, [ownGroup, pricing.usableGroup])

  const selectedGroup =
    groupOverride && groupOptions.some((item) => item.value === groupOverride)
      ? groupOverride
      : ownGroup

  const channelQuery = useQuery({
    queryKey: ['channel-status', 'channels', selectedGroup, hours],
    queryFn: ({ signal }) =>
      getChannelStatus({ group: selectedGroup, hours, signal }),
    refetchInterval: REFETCH_INTERVAL_MS,
  })

  const perfQuery = useQuery({
    queryKey: ['channel-status', 'perf-metrics', selectedGroup, hours],
    queryFn: async () =>
      requireServerSuccess(
        await getPerfMetricsSummary(hours, undefined, selectedGroup)
      ),
    refetchInterval: REFETCH_INTERVAL_MS,
    retry: false,
    meta: { errorToast: false },
  })

  const lastUpdatedAt = Math.max(
    channelQuery.dataUpdatedAt,
    perfQuery.dataUpdatedAt
  )
  const anchorNowSec =
    lastUpdatedAt > 0 ? Math.floor(lastUpdatedAt / 1000) : mountNowSec

  const perfData = perfQuery.data?.data
  const channelRows = useMemo(
    () => buildChannelMonitorRows(channelQuery.data ?? [], anchorNowSec, hours),
    [anchorNowSec, channelQuery.data, hours]
  )
  const modelRows = useMemo(
    () =>
      buildModelMonitorRows(
        perfData?.models ?? [],
        pricing.models,
        selectedGroup,
        anchorNowSec,
        hours
      ),
    [anchorNowSec, hours, perfData?.models, pricing.models, selectedGroup]
  )

  const vendors = useMemo(() => {
    const names = new Set<string>()
    for (const row of modelRows) {
      if (row.vendorName) names.add(row.vendorName)
    }
    return [...names].sort((a, b) => a.localeCompare(b))
  }, [modelRows])

  const activeVendor =
    vendor !== 'all' && vendors.includes(vendor) ? vendor : 'all'

  const filteredChannels = useMemo(
    () => filterChannelRows(channelRows, { search, health, sort }),
    [channelRows, health, search, sort]
  )
  const filteredModels = useMemo(
    () =>
      filterModelRows(modelRows, {
        search,
        vendor: activeVendor,
        health,
        sort,
      }),
    [activeVendor, health, modelRows, search, sort]
  )

  const summary = useMemo(
    () => computeStatusSummary(channelRows, perfData?.summary, modelRows),
    [channelRows, modelRows, perfData?.summary]
  )

  const hasModelTraffic = summary.activeModels > 0
  const matrixSubject: MonitorSubject =
    matrixSubjectOverride ?? (hasModelTraffic ? 'models' : 'channels')
  const detailSubject: MonitorSubject = detailSubjectOverride ?? 'channels'

  const hasActiveFilters =
    health !== 'all' ||
    activeVendor !== 'all' ||
    sort !== 'default' ||
    search.trim() !== ''

  const initialLoading = channelQuery.isLoading || perfQuery.isLoading
  const isFetching = channelQuery.isFetching || perfQuery.isFetching
  const spec = getTimeRangeSpec(hours)

  function handleRefresh() {
    void Promise.all([channelQuery.refetch(), perfQuery.refetch()])
  }

  function handleResetFilters() {
    setHealth('all')
    setVendor('all')
    setSort('default')
    setSearch('')
    setDetailVisibleLimit(DETAIL_PAGE_SIZE)
  }

  function handleGroupChange(nextGroup: string) {
    setGroupOverride(nextGroup)
    setVendor('all')
    setHeatmapExpanded(false)
    setDetailVisibleLimit(DETAIL_PAGE_SIZE)
  }

  function handleHoursChange(nextHours: TimeRangeHours) {
    setHours(nextHours)
    setHeatmapExpanded(false)
    setDetailVisibleLimit(DETAIL_PAGE_SIZE)
  }

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Channel Status')}</SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <div className='space-y-4'>
          <StatusHeaderCard
            overallState={summary.overallState}
            servingChannels={summary.servingChannels}
            totalChannels={summary.totalChannels}
            loading={initialLoading}
            isFetching={isFetching}
            lastUpdatedAt={lastUpdatedAt}
            onRefresh={handleRefresh}
            group={selectedGroup}
            groupOptions={groupOptions}
            onGroupChange={handleGroupChange}
            vendor={activeVendor}
            vendors={vendors}
            onVendorChange={(nextVendor) => {
              setVendor(nextVendor)
              setDetailVisibleLimit(DETAIL_PAGE_SIZE)
            }}
            health={health}
            onHealthChange={(nextHealth) => {
              setHealth(nextHealth)
              setDetailVisibleLimit(DETAIL_PAGE_SIZE)
            }}
            sort={sort}
            onSortChange={setSort}
            search={search}
            onSearchChange={(nextSearch) => {
              setSearch(nextSearch)
              setDetailVisibleLimit(DETAIL_PAGE_SIZE)
            }}
            hours={hours}
            onHoursChange={handleHoursChange}
            hasActiveFilters={hasActiveFilters}
            onResetFilters={handleResetFilters}
          />

          {channelQuery.isError && !channelQuery.data ? (
            <ErrorState
              onRetry={() => void channelQuery.refetch()}
              className='bg-card rounded-xl border'
            />
          ) : (
            <>
              <SummaryKpiGrid
                summary={summary}
                windowLabel={t(spec.windowLabelKey)}
                loading={initialLoading}
              />

              {perfQuery.isError && !perfQuery.data && (
                <Alert>
                  <AlertTriangle className='size-4' aria-hidden='true' />
                  <AlertDescription>
                    {t(
                      'Model metrics unavailable; showing channel status only.'
                    )}
                  </AlertDescription>
                </Alert>
              )}

              <AvailabilityHeatmapCard
                subject={matrixSubject}
                onSubjectChange={(next) => {
                  setMatrixSubjectOverride(next)
                  setHeatmapExpanded(false)
                }}
                channelRows={filteredChannels}
                modelRows={filteredModels}
                hours={hours}
                group={selectedGroup}
                loading={initialLoading}
                expanded={heatmapExpanded}
                onToggleExpanded={() => setHeatmapExpanded((prev) => !prev)}
                hasActiveFilters={hasActiveFilters}
              />

              <StatusDetailCard
                subject={detailSubject}
                onSubjectChange={(next) => {
                  setDetailSubjectOverride(next)
                  setDetailVisibleLimit(DETAIL_PAGE_SIZE)
                }}
                quickFilter={detailQuickFilter}
                onQuickFilterChange={(next) => {
                  setDetailQuickFilter(next)
                  setDetailVisibleLimit(DETAIL_PAGE_SIZE)
                }}
                channelRows={filteredChannels}
                modelRows={filteredModels}
                group={selectedGroup}
                loading={initialLoading}
                visibleLimit={detailVisibleLimit}
                onShowMore={() =>
                  setDetailVisibleLimit((prev) => prev + DETAIL_PAGE_SIZE)
                }
                hasActiveFilters={hasActiveFilters}
              />
            </>
          )}
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
