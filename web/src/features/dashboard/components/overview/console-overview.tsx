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
import {
  Activity,
  ArrowRight,
  ArrowUpRight,
  Box,
  ChartNoAxesColumnIncreasing,
  Clock3,
  Coins,
  KeyRound,
  Layers,
  Rocket,
  Wallet,
} from 'lucide-react'
import { lazy, Suspense, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { Button } from '@/components/ui/button'
import { Card } from '@/components/ui/card'
import { IconBadge } from '@/components/ui/icon-badge'
import { Skeleton } from '@/components/ui/skeleton'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { getChannelStatus } from '@/features/channel-status/api'
import {
  getUserQuotaDates,
  getUserRequestSummary,
} from '@/features/dashboard/api'
import { getApiKeys } from '@/features/keys/api'
import { ApiEndpointStrip } from '@/features/keys/components/api-endpoint-strip'
import { formatLatency } from '@/features/performance-metrics/lib/format'
import { usePricingData } from '@/features/pricing/hooks'
import { useIsSidebarModuleVisible } from '@/hooks/use-sidebar-config'
import { useSystemConfig } from '@/hooks/use-system-config'
import { toIntlLocale } from '@/i18n/languages'
import {
  formatNumber,
  formatPercent,
  formatQuota,
  formatTokenVolume,
} from '@/lib/format'
import { requireServerSuccess } from '@/lib/server-error-message'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

import {
  buildUsageSeries,
  getMonthToDateWindow,
  getUsageWindow,
  sumUsage,
  USAGE_RANGE_OPTIONS,
  type UsageRangeDays,
} from '../../lib/usage-series'
import type { QuotaDataItem } from '../../types'
import { PanelWrapper } from '../ui/panel-wrapper'
import { AnnouncementsPanel } from './announcements-panel'
import { MetricTile } from './metric-tile'

const LazyUsageTrendChart = lazy(() =>
  import('./usage-trend-chart').then((m) => ({
    default: m.UsageTrendChart,
  }))
)

const RANGE_LABEL_KEY: Record<UsageRangeDays, string> = {
  1: 'Last 24 hours',
  7: 'Last 7 days',
  30: 'Last 30 days',
}

async function fetchUsage(
  startTimestamp: number,
  endTimestamp: number
): Promise<QuotaDataItem[]> {
  const res = requireServerSuccess(
    await getUserQuotaDates({
      start_timestamp: startTimestamp,
      end_timestamp: endTimestamp,
    })
  )
  return res.data ?? []
}

function useChannelHealth() {
  const userId = useAuthStore((state) => state.auth.user?.id)
  const query = useQuery({
    queryKey: ['overview', 'channel-health', userId],
    queryFn: ({ signal }) => getChannelStatus({ signal }),
  })
  const health = useMemo(() => {
    const rows = query.data ?? []
    const active = rows.filter((row) => row.status === 1)
    const requests = rows.reduce((sum, row) => sum + (row.requests ?? 0), 0)
    const successes = rows.reduce((sum, row) => sum + (row.successes ?? 0), 0)
    const latencies = active
      .map((row) => row.response_time)
      .filter((value) => value > 0)
    let successRate: number | null = null
    if (requests > 0) {
      successRate = (successes / requests) * 100
    } else {
      // Non-admin responses redact raw counts; only channel rates remain.
      const rates = rows
        .map((row) => row.success_rate)
        .filter(
          (value): value is number =>
            typeof value === 'number' && Number.isFinite(value) && value >= 0
        )
      if (rates.length > 0) {
        successRate =
          rates.reduce((sum, value) => sum + value, 0) / rates.length
      }
    }
    return {
      serving: rows.length ? `${active.length}/${rows.length}` : '—',
      success: successRate === null ? '—' : formatPercent(successRate),
      latency: latencies.length
        ? formatLatency(
            latencies.reduce((sum, value) => sum + value, 0) / latencies.length
          )
        : '—',
    }
  }, [query.data])
  return { ...health, loading: query.isLoading }
}

const shortcutClass =
  'text-primary inline-flex items-center gap-1 font-medium underline-offset-4 hover:underline'

function AccessPanel(props: {
  keysVisible: boolean
  health: ReturnType<typeof useChannelHealth>
}) {
  const { t } = useTranslation()
  const { systemName } = useSystemConfig()
  const { usableGroup, groupRatio, isLoading, error, refetch } =
    usePricingData()
  const groups = Object.entries(usableGroup)
  const statusVisible = useIsSidebarModuleVisible('/channel-status')
  const health = props.health

  return (
    <Card className='min-w-0 gap-0 py-0' data-card-hover='false'>
      <div className='from-primary/5 to-primary/10 border-b bg-linear-to-br px-4 pt-4 pb-1 sm:px-5 sm:pt-5'>
        <div className='mb-4 flex flex-wrap items-start justify-between gap-3'>
          <div className='min-w-0 flex-1 basis-64 wrap-anywhere'>
            <h3 className='text-lg font-semibold tracking-tight sm:text-xl'>
              {t('console.promoTitle', { name: systemName })}
            </h3>
            <p className='text-muted-foreground mt-1.5 text-sm leading-relaxed'>
              {t('console.promoDesc')}
            </p>
          </div>
          <div className='flex flex-wrap items-center gap-2 sm:flex-col'>
            {props.keysVisible && (
              <Button size='lg' render={<Link to='/keys' />}>
                <Layers data-icon='inline-start' aria-hidden='true' />
                {t('Create API Key')}
                <ArrowRight data-icon='inline-end' aria-hidden='true' />
              </Button>
            )}
            <Link to='/docs' className={cn(shortcutClass, 'text-xs')}>
              {t('docs.title')}
              <ArrowUpRight className='size-3.5' aria-hidden='true' />
            </Link>
          </div>
        </div>
        <div className='border-primary/15 border-t pt-3'>
          <ApiEndpointStrip />
        </div>
      </div>
      <section aria-label={t('Channel health')} className='px-4 py-4 sm:px-5'>
        <div className='flex flex-wrap items-center justify-between gap-2'>
          <h3 className='flex items-center gap-2 font-semibold'>
            <Activity className='text-primary size-4' aria-hidden='true' />
            {t('Channel health')}
          </h3>
          {statusVisible && (
            <Link to='/channel-status' className={cn(shortcutClass, 'text-xs')}>
              {t('View details')}
              <ArrowRight className='size-3.5' aria-hidden='true' />
            </Link>
          )}
        </div>
        <dl className='mt-3 grid grid-cols-3 gap-2 text-xs'>
          {[
            [t('console.health.serving'), health.serving],
            [t('console.health.success'), health.success],
            [t('console.health.latency'), health.latency],
          ].map(([label, value]) => (
            <div
              key={label}
              className='flex flex-wrap items-baseline gap-x-2 gap-y-1'
            >
              <dt className='text-muted-foreground'>{label}</dt>
              <dd className='text-sm font-semibold tabular-nums'>
                {health.loading ? <Skeleton className='h-4 w-10' /> : value}
              </dd>
            </div>
          ))}
        </dl>
        <p className='text-muted-foreground mt-2 text-xs'>
          {t('console.health.hint')}
        </p>
      </section>
      <div className='px-4 pb-2 sm:px-5'>
        <div className='bg-primary/5 text-muted-foreground flex items-center justify-between gap-4 rounded-md px-2.5 py-2 text-xs font-medium'>
          <span>
            {t('Group')} / {t('Description')}
          </span>
          {props.keysVisible && <span>{t('Actions')}</span>}
        </div>
        {isLoading && <Skeleton className='my-2 h-12' />}
        {error && (
          <ErrorState
            title={t('Failed to load')}
            className='min-h-0'
            onRetry={() => void refetch()}
          />
        )}
        {!isLoading && !error && !groups.length && (
          <p className='text-muted-foreground py-6 text-center text-sm'>
            {t('console.noGroups')}
          </p>
        )}
        <ul
          aria-label={t('Groups')}
          className='max-h-96 divide-y overflow-y-auto'
        >
          {groups.map(([name, description]) => (
            <li
              key={name}
              className='flex items-center justify-between gap-3 px-2.5 py-3'
            >
              <div className='min-w-0'>
                <div className='flex flex-wrap items-center gap-2'>
                  <span className='font-medium wrap-anywhere'>{name}</span>
                  {Number.isFinite(groupRatio[name]) && (
                    <span className='bg-primary/10 text-primary rounded px-1.5 py-0.5 text-xs tabular-nums'>
                      <span className='sr-only'>{t('Ratio')} </span>
                      {groupRatio[name].toFixed(2)}x
                    </span>
                  )}
                </div>
                {typeof description === 'string' && description && (
                  <p className='text-muted-foreground mt-1 text-xs leading-relaxed wrap-anywhere'>
                    {description}
                  </p>
                )}
              </div>
              {props.keysVisible && (
                <Link
                  to='/keys'
                  className='bg-primary/10 text-primary hover:bg-primary/15 inline-flex shrink-0 items-center gap-1 rounded-md px-2 py-1.5 text-xs font-medium'
                >
                  {t('console.createKey')}
                  <ArrowRight className='size-3' aria-hidden='true' />
                </Link>
              )}
            </li>
          ))}
        </ul>
      </div>
    </Card>
  )
}

function QuickGuide(props: { keysVisible: boolean; walletVisible: boolean }) {
  const { t } = useTranslation()
  const steps = [
    {
      to: '/keys',
      title: t('console.guideCreateKey'),
      detail: t('Create a key for your app or service'),
      visible: props.keysVisible,
    },
    {
      to: '/wallet',
      title: t('console.guideTopUp'),
      detail: t('Keep enough balance before production traffic'),
      visible: props.walletVisible,
    },
    {
      to: '/docs',
      title: t('console.guideCall'),
      detail: t('docs.subtitle'),
      visible: true,
    },
  ].filter((step) => step.visible)
  return (
    <PanelWrapper
      title={
        <h3 className='flex items-center gap-2 text-base'>
          <IconBadge tone='primary' size='sm'>
            <Rocket />
          </IconBadge>
          {steps.length === 3 ? t('console.guideTitle') : t('Setup guide')}
        </h3>
      }
      className='rounded-xl'
      contentClassName='py-0 sm:py-0'
    >
      <ol className='divide-y'>
        {steps.map((step, index) => (
          <li key={step.to}>
            <Link
              to={step.to}
              className='group flex items-start gap-3 py-4 text-sm'
            >
              <IconBadge
                tone='primary'
                size='xs'
                className='text-xs font-semibold'
              >
                {index + 1}
              </IconBadge>
              <span className='min-w-0 flex-1'>
                <span className='group-hover:text-primary font-medium'>
                  {step.title}
                </span>
                <span className='text-muted-foreground mt-1 block text-xs leading-relaxed'>
                  {step.detail}
                </span>
              </span>
              <ArrowRight
                className='text-primary mt-0.5 size-4 shrink-0'
                aria-hidden='true'
              />
            </Link>
          </li>
        ))}
      </ol>
    </PanelWrapper>
  )
}

export function ConsoleOverview() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const user = useAuthStore((state) => state.auth.user)
  const walletVisible = useIsSidebarModuleVisible('/wallet')
  const ordersVisible = useIsSidebarModuleVisible('/orders')
  const keysVisible = useIsSidebarModuleVisible('/keys')
  const [rangeDays, setRangeDays] = useState<UsageRangeDays>(7)
  const health = useChannelHealth()

  // All windows use the same snapshot. Today's figures stay independent of the chart tabs.
  const [nowSec] = useState(() => Math.floor(Date.now() / 1000))
  const midnight = new Date(nowSec * 1000).setHours(0, 0, 0, 0) / 1000
  const summaryQuery = useQuery({
    queryKey: ['overview', 'request-summary', user?.id, midnight, nowSec],
    queryFn: async ({ signal }) =>
      requireServerSuccess(
        await getUserRequestSummary(
          { start_timestamp: midnight, end_timestamp: nowSec },
          signal
        )
      ).data,
    staleTime: 60_000,
  })
  const usageWindow = useMemo(
    () => getUsageWindow(rangeDays, nowSec),
    [nowSec, rangeDays]
  )
  const monthWindow = useMemo(() => getMonthToDateWindow(nowSec), [nowSec])
  const keysQuery = useQuery({
    queryKey: ['overview', 'key-count', user?.id],
    queryFn: async () =>
      requireServerSuccess(await getApiKeys({ p: 1, size: 1 })),
    enabled: keysVisible,
  })
  const usageQuery = useQuery({
    queryKey: [
      'overview',
      'usage',
      user?.id,
      usageWindow.start_timestamp,
      usageWindow.end_timestamp,
    ],
    queryFn: () =>
      fetchUsage(usageWindow.start_timestamp, usageWindow.end_timestamp),
  })
  const monthQuery = useQuery({
    queryKey: [
      'overview',
      'month-usage',
      user?.id,
      monthWindow.start_timestamp,
      monthWindow.end_timestamp,
    ],
    queryFn: () =>
      fetchUsage(monthWindow.start_timestamp, monthWindow.end_timestamp),
  })
  const series = useMemo(
    () => buildUsageSeries(usageQuery.data ?? [], usageWindow),
    [usageQuery.data, usageWindow]
  )
  const period = useMemo(
    () => sumUsage(usageQuery.data ?? []),
    [usageQuery.data]
  )
  const { today, monthUsage } = useMemo(() => {
    const rows = monthQuery.data ?? []
    return {
      today: sumUsage(
        rows.filter(
          (row) => row.created_at >= midnight && row.created_at <= nowSec
        )
      ),
      monthUsage: sumUsage(rows).quota,
    }
  }, [midnight, monthQuery.data, nowSec])
  const summary = summaryQuery.data
  const duration = summary?.average_use_time
  // The hourly usage rollup can lag behind logs. Keep the total and split on
  // the same snapshot, using the rollup only if the summary is unavailable.
  const todayTokens = summary
    ? summary.prompt_tokens + summary.completion_tokens
    : today.tokens
  const todayState = {
    loading: monthQuery.isLoading,
    failed: monthQuery.isError,
  }
  const keyCount = keysQuery.data?.data?.total

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {t('Dashboard Overview')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Description>
        {t('console.welcome')}
      </SectionPageLayout.Description>
      <SectionPageLayout.Content>
        <div className='@container/overview flex min-w-0 flex-col gap-4 sm:gap-5'>
          <section
            aria-label={t('Usage at a glance')}
            className='grid grid-cols-2 gap-2 @xl/overview:grid-cols-3 @xl/overview:gap-3 @5xl/overview:grid-cols-6'
          >
            <MetricTile
              icon={Wallet}
              tone='teal'
              label={t('Balance')}
              value={
                <span className='text-teal-700 dark:text-teal-300'>
                  {user?.quota == null ? '—' : formatQuota(user.quota)}
                </span>
              }
              hint={
                <>
                  {t('console.availableBalance')}
                  {walletVisible && (
                    <Button
                      variant='link'
                      size='xs'
                      className='h-auto px-0'
                      render={<Link to='/wallet' />}
                    >
                      {t('Recharge')}
                    </Button>
                  )}
                </>
              }
            />
            <MetricTile
              icon={KeyRound}
              tone='blue'
              label={t('API Keys')}
              loading={keysQuery.isLoading}
              failed={!keysVisible || keysQuery.isError || keyCount == null}
              value={formatNumber(keyCount, locale)}
              hint={
                <>
                  {t('console.keysCreated')}
                  {keysVisible && (
                    <Link to='/keys' className={shortcutClass}>
                      {t('Manage')}
                    </Link>
                  )}
                </>
              }
            />
            <MetricTile
              icon={ChartNoAxesColumnIncreasing}
              tone='emerald'
              label={t('console.todayRequests')}
              {...todayState}
              value={formatNumber(today.count, locale)}
              hint={
                <>
                  {t('Total requests')}{' '}
                  {formatNumber(user?.request_count, locale)}
                </>
              }
            />
            <MetricTile
              icon={Coins}
              tone='violet'
              label={t('console.todayCost')}
              {...todayState}
              value={
                <span className='text-violet-700 dark:text-violet-300'>
                  {formatQuota(today.quota)}
                </span>
              }
              hint={
                <>
                  {t('Total spend')}{' '}
                  {user?.used_quota == null
                    ? '—'
                    : formatQuota(user.used_quota)}
                </>
              }
            />
            <MetricTile
              icon={Box}
              tone='amber'
              label={t('console.todayTokens')}
              loading={
                summaryQuery.isLoading || (!summary && todayState.loading)
              }
              failed={!summary && todayState.failed}
              value={
                <span title={formatNumber(todayTokens, locale)}>
                  {formatTokenVolume(todayTokens)}
                </span>
              }
              hint={
                summary ? (
                  <span className='flex flex-col @min-[10rem]/tile:block'>
                    <span
                      className='whitespace-nowrap'
                      title={formatNumber(summary.prompt_tokens, locale)}
                    >
                      {t('Input')} {formatTokenVolume(summary.prompt_tokens)}
                    </span>
                    <span className='hidden @min-[10rem]/tile:inline'> / </span>
                    <span
                      className='whitespace-nowrap'
                      title={formatNumber(summary.completion_tokens, locale)}
                    >
                      {t('Output')}{' '}
                      {formatTokenVolume(summary.completion_tokens)}
                    </span>
                  </span>
                ) : (
                  t('console.tokenHint')
                )
              }
            />
            <MetricTile
              icon={Clock3}
              tone='rose'
              label={t('console.health.latency')}
              value={duration == null ? '—' : `${duration.toFixed(1)}s`}
              loading={summaryQuery.isLoading}
              failed={summaryQuery.isError}
              hint={t('Average duration of past requests')}
            />
          </section>
          <div className='grid min-w-0 items-start gap-4 @4xl/overview:grid-cols-[minmax(0,2fr)_minmax(17rem,1fr)] @4xl/overview:gap-5'>
            <AccessPanel keysVisible={keysVisible} health={health} />
            <aside className='flex min-w-0 flex-col gap-4 sm:gap-5'>
              <AnnouncementsPanel includeNotice />
              <QuickGuide
                keysVisible={keysVisible}
                walletVisible={walletVisible}
              />
            </aside>
          </div>
          <Card
            role='region'
            aria-label={t('Usage data')}
            className='min-w-0 gap-3 pb-0'
            data-card-hover='false'
          >
            <div className='flex flex-wrap items-center justify-between gap-3 px-4 sm:px-5'>
              <div className='flex flex-wrap items-center gap-x-4 gap-y-1'>
                <h3 className='text-base font-semibold'>{t('Usage data')}</h3>
                <span className='text-muted-foreground flex items-center gap-1.5 text-xs'>
                  {t('Usage this month')}
                  {monthQuery.isLoading && <Skeleton className='h-4 w-16' />}
                  {!monthQuery.isLoading && (
                    <span className='text-foreground font-medium tabular-nums'>
                      {monthQuery.isError ? '—' : formatQuota(monthUsage)}
                    </span>
                  )}
                </span>
                {walletVisible && ordersVisible && (
                  <Button
                    variant='link'
                    size='xs'
                    className='px-0'
                    render={<Link to='/orders' />}
                  >
                    {t('View all')}
                    <ArrowRight data-icon='inline-end' aria-hidden='true' />
                  </Button>
                )}
              </div>
              <Tabs
                value={String(rangeDays)}
                onValueChange={(value) =>
                  setRangeDays(Number(value) as UsageRangeDays)
                }
                className='min-w-0'
              >
                <TabsList className='h-auto max-w-full'>
                  {USAGE_RANGE_OPTIONS.map((days) => (
                    <TabsTrigger
                      key={days}
                      value={String(days)}
                      className='flex-none text-xs whitespace-nowrap'
                    >
                      {t(RANGE_LABEL_KEY[days])}
                    </TabsTrigger>
                  ))}
                </TabsList>
              </Tabs>
            </div>
            {usageQuery.isError ? (
              <ErrorState
                title={t('Failed to load')}
                onRetry={() => void usageQuery.refetch()}
              />
            ) : (
              <Suspense fallback={<Skeleton className='h-[21.5rem]' />}>
                <LazyUsageTrendChart
                  series={series}
                  bucket={usageWindow.bucket}
                  totals={period}
                  loading={usageQuery.isLoading}
                />
              </Suspense>
            )}
          </Card>
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
