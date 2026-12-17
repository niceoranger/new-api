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
import { ArrowRight } from 'lucide-react'
import { lazy, Suspense, useMemo, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { SectionPageLayout } from '@/components/layout'
import { RichContent } from '@/components/rich-content'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { getUserQuotaDates } from '@/features/dashboard/api'
import { getApiKeys } from '@/features/keys/api'
import { usePricingData } from '@/features/pricing/hooks'
import { useIsSidebarModuleVisible } from '@/hooks/use-sidebar-config'
import { useSystemConfig } from '@/hooks/use-system-config'
import { toIntlLocale } from '@/i18n/languages'
import { api } from '@/lib/api'
import { formatNumber, formatPercent, formatQuota } from '@/lib/format'
import { requireServerSuccess } from '@/lib/server-error-message'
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

interface ChannelHealthRow {
  id: number
  name: string
  status: number
  response_time: number
  requests: number
  successes: number
  success_rate?: number | null
}

async function fetchChannelHealth(): Promise<ChannelHealthRow[]> {
  const res = await api.get<{
    success: boolean
    message?: string
    data?: ChannelHealthRow[]
  }>('/api/channels/status', { disableDuplicate: true })
  const body = requireServerSuccess(res.data)
  return body.data ?? []
}

async function fetchNotice(): Promise<string> {
  const res = await api.get<string | { data?: string }>('/api/notice')
  const payload = res.data
  if (typeof payload === 'string') return payload
  return payload?.data ?? ''
}

/** Value slot for a remote number: skeleton while loading, a dash on failure. */
function AsyncValue(props: {
  loading: boolean
  failed: boolean
  children: ReactNode
}) {
  if (props.loading) return <Skeleton className='h-7 w-24' />
  if (props.failed) return '—'
  return props.children
}

function MetricValue(props: {
  label: string
  value: ReactNode
  hint?: ReactNode
}) {
  return (
    <div className='min-w-0'>
      <p className='text-muted-foreground text-xs'>{props.label}</p>
      {/* A div, not a p: the loading skeleton rendered inside is a block. */}
      <div className='text-foreground mt-1.5 text-xl font-medium tracking-tight tabular-nums sm:text-2xl'>
        {props.value}
      </div>
      {props.hint != null && (
        <p className='text-muted-foreground mt-1 text-[11px]'>{props.hint}</p>
      )}
    </div>
  )
}

export function ConsoleOverview() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const user = useAuthStore((state) => state.auth.user)
  const { systemName } = useSystemConfig()
  const walletVisible = useIsSidebarModuleVisible('/wallet')
  const ordersVisible = useIsSidebarModuleVisible('/orders')
  const { usableGroup, groupRatio } = usePricingData()
  const [rangeDays, setRangeDays] = useState<UsageRangeDays>(7)

  // One "now" per mount keeps every window below anchored to the same instant.
  const nowSec = useMemo(() => Math.floor(Date.now() / 1000), [])
  const usageWindow = useMemo(
    () => getUsageWindow(rangeDays, nowSec),
    [nowSec, rangeDays]
  )
  const monthWindow = useMemo(() => getMonthToDateWindow(nowSec), [nowSec])

  const keysQuery = useQuery({
    queryKey: ['overview', 'key-count'],
    queryFn: () => getApiKeys({ p: 1, size: 1 }),
  })
  const usageQuery = useQuery({
    queryKey: [
      'overview',
      'usage',
      usageWindow.start_timestamp,
      usageWindow.end_timestamp,
    ],
    queryFn: () =>
      fetchUsage(usageWindow.start_timestamp, usageWindow.end_timestamp),
  })
  const monthQuery = useQuery({
    queryKey: ['overview', 'month-usage', monthWindow.start_timestamp],
    queryFn: () =>
      fetchUsage(monthWindow.start_timestamp, monthWindow.end_timestamp),
  })
  const noticeQuery = useQuery({
    queryKey: ['overview', 'notice'],
    queryFn: fetchNotice,
  })
  const healthQuery = useQuery({
    queryKey: ['overview', 'channel-health'],
    queryFn: fetchChannelHealth,
  })

  const series = useMemo(
    () => buildUsageSeries(usageQuery.data ?? [], usageWindow),
    [usageQuery.data, usageWindow]
  )
  const period = useMemo(
    () => sumUsage(usageQuery.data ?? []),
    [usageQuery.data]
  )
  const monthUsage = useMemo(
    () => sumUsage(monthQuery.data ?? []).quota,
    [monthQuery.data]
  )

  const health = useMemo(() => {
    const rows = healthQuery.data ?? []
    const active = rows.filter((row) => row.status === 1)
    const requests = rows.reduce((sum, row) => sum + row.requests, 0)
    const successes = rows.reduce((sum, row) => sum + row.successes, 0)
    const latencies = active
      .map((row) => row.response_time)
      .filter((value) => value > 0)
    let successRate: number | null = null
    if (requests > 0) {
      successRate = (successes / requests) * 100
    } else {
      // Non-admin responses redact raw request/success counts and return only
      // per-channel success_rate percentages.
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
      total: rows.length,
      active: active.length,
      successRate,
      avgLatency:
        latencies.length > 0
          ? latencies.reduce((sum, value) => sum + value, 0) / latencies.length
          : null,
    }
  }, [healthQuery.data])

  const remainQuota = Number(user?.quota ?? 0)
  const usedQuota = Number(user?.used_quota ?? 0)
  const requestCount = Number(user?.request_count ?? 0)
  const keyCount = keysQuery.data?.data?.total ?? 0
  const groups = Object.entries(usableGroup)

  const noticeText = (noticeQuery.data ?? '').trim()
  let noticeContent: ReactNode
  if (noticeQuery.isLoading) {
    noticeContent = <Skeleton className='h-16 w-full' />
  } else if (noticeText) {
    noticeContent = (
      <div className='text-muted-foreground mt-3 max-h-72 overflow-y-auto text-sm leading-relaxed'>
        <RichContent mode='markdown' content={noticeText} />
      </div>
    )
  } else {
    noticeContent = (
      <p className='text-muted-foreground mt-3 text-sm'>
        {t('console.noNotices')}
      </p>
    )
  }

  const usagePending = usageQuery.isLoading
  const usageFailed = usageQuery.isError

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>
        {t('Dashboard Overview')}
      </SectionPageLayout.Title>
      <SectionPageLayout.Description>
        {t('console.welcome')}
      </SectionPageLayout.Description>
      <SectionPageLayout.Actions>
        <Tabs
          value={String(rangeDays)}
          onValueChange={(value) =>
            setRangeDays(Number(value) as UsageRangeDays)
          }
        >
          <TabsList className='border-border bg-card h-9 rounded-lg border p-0.5'>
            {USAGE_RANGE_OPTIONS.map((days) => (
              <TabsTrigger
                key={days}
                value={String(days)}
                className='border-border data-active:bg-primary data-active:text-primary-foreground h-full rounded-md border-0 px-3 text-xs font-normal data-active:border-transparent data-active:shadow-none [&+&]:border-l'
              >
                {t(RANGE_LABEL_KEY[days])}
              </TabsTrigger>
            ))}
          </TabsList>
        </Tabs>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='flex flex-col gap-8'>
          <div className='grid gap-4 xl:grid-cols-[20rem_minmax(0,1fr)] xl:gap-6'>
            <section
              aria-label={t('Balance')}
              className='border-border flex min-w-0 flex-col rounded-2xl border bg-[linear-gradient(135deg,color-mix(in_oklch,var(--chart-1)_14%,var(--card))_0%,var(--card)_55%,color-mix(in_oklch,var(--chart-3)_8%,var(--card))_100%)] p-5'
            >
              <p className='text-muted-foreground text-xs'>
                {t('Current balance')}
              </p>
              <p
                className='mt-2 truncate text-3xl font-medium tracking-tight tabular-nums sm:text-4xl'
                title={formatQuota(remainQuota)}
              >
                {formatQuota(remainQuota)}
              </p>
              <p className='text-muted-foreground mt-6 text-xs'>
                {t('Usage this month')}
              </p>
              <div className='mt-1 text-sm font-medium tabular-nums'>
                <AsyncValue
                  loading={monthQuery.isLoading}
                  failed={monthQuery.isError}
                >
                  {formatQuota(monthUsage)}
                </AsyncValue>
              </div>
              {walletVisible && (
                <div className='mt-auto flex items-center gap-2 pt-8'>
                  <Button render={<Link to='/wallet' />}>
                    {t('Recharge')}
                  </Button>
                  <Button
                    variant='ghost'
                    className='text-foreground'
                    render={
                      <Link to={ordersVisible ? '/orders' : '/usage-logs'} />
                    }
                  >
                    {t('View all')}
                  </Button>
                </div>
              )}
            </section>

            <Suspense
              fallback={<Skeleton className='h-[21.5rem] rounded-2xl' />}
            >
              <LazyUsageTrendChart
                series={series}
                bucket={usageWindow.bucket}
                totals={period}
                loading={usagePending}
              />
            </Suspense>
          </div>

          <section
            aria-labelledby='console-usage-data-title'
            className='border-t pt-8'
          >
            <h3
              id='console-usage-data-title'
              className='text-base font-semibold'
            >
              {t('Usage data')}
            </h3>
            <div className='mt-6 grid gap-8 xl:grid-cols-3 xl:gap-0'>
              <div className='xl:pr-8'>
                <p className='mb-4 text-sm font-medium'>
                  {t(RANGE_LABEL_KEY[rangeDays])}
                </p>
                <div className='grid grid-cols-2 gap-4 sm:grid-cols-3'>
                  <MetricValue
                    label={t('Spending')}
                    value={
                      <AsyncValue loading={usagePending} failed={usageFailed}>
                        {formatQuota(period.quota)}
                      </AsyncValue>
                    }
                  />
                  <MetricValue
                    label={t('Requests')}
                    value={
                      <AsyncValue loading={usagePending} failed={usageFailed}>
                        {formatNumber(period.count, locale)}
                      </AsyncValue>
                    }
                  />
                  <MetricValue
                    label={t('Tokens')}
                    hint={
                      usagePending || usageFailed ? undefined : (
                        <>
                          {t('Cache Read')}{' '}
                          {formatNumber(period.cacheReadTokens, locale)}
                          {' · '}
                          {t('Cache Creation')}{' '}
                          {formatNumber(period.cacheCreationTokens, locale)}
                        </>
                      )
                    }
                    value={
                      <AsyncValue loading={usagePending} failed={usageFailed}>
                        {formatNumber(period.tokens, locale)}
                      </AsyncValue>
                    }
                  />
                </div>
              </div>

              <div className='border-t pt-8 xl:border-t-0 xl:border-l xl:pr-8 xl:pl-8'>
                <p className='mb-4 text-sm font-medium'>{t('Cumulative')}</p>
                <div className='grid grid-cols-2 gap-4 sm:grid-cols-3'>
                  <MetricValue
                    label={t('Total spend')}
                    value={formatQuota(usedQuota)}
                  />
                  <MetricValue
                    label={t('Total requests')}
                    value={formatNumber(requestCount, locale)}
                  />
                  <MetricValue
                    label={t('API Keys')}
                    value={
                      <AsyncValue
                        loading={keysQuery.isLoading}
                        failed={keysQuery.isError}
                      >
                        {formatNumber(keyCount, locale)}
                      </AsyncValue>
                    }
                  />
                </div>
              </div>

              <div className='border-t pt-8 xl:border-t-0 xl:border-l xl:pl-8'>
                <p className='mb-4 text-sm font-medium'>
                  {t('Channel health')}
                </p>
                <div className='grid grid-cols-2 gap-4 sm:grid-cols-3'>
                  <MetricValue
                    label={t('console.health.serving')}
                    value={
                      <AsyncValue
                        loading={healthQuery.isLoading}
                        failed={healthQuery.isError}
                      >
                        {health.total > 0
                          ? `${health.active}/${health.total}`
                          : '—'}
                      </AsyncValue>
                    }
                  />
                  <MetricValue
                    label={t('console.health.success')}
                    value={
                      <AsyncValue
                        loading={healthQuery.isLoading}
                        failed={healthQuery.isError}
                      >
                        {health.successRate === null
                          ? '—'
                          : formatPercent(health.successRate)}
                      </AsyncValue>
                    }
                  />
                  <MetricValue
                    label={t('console.health.latency')}
                    value={
                      <AsyncValue
                        loading={healthQuery.isLoading}
                        failed={healthQuery.isError}
                      >
                        {health.avgLatency === null
                          ? '—'
                          : `${health.avgLatency.toFixed(0)} ms`}
                      </AsyncValue>
                    }
                  />
                </div>
                <p className='text-muted-foreground mt-3 text-[11px]'>
                  {t('console.health.hint')}
                </p>
              </div>
            </div>
          </section>

          <section className='grid gap-10 border-t pt-8 lg:grid-cols-[minmax(0,1.5fr)_minmax(0,1fr)]'>
            <div className='min-w-0'>
              <h3 className='text-base font-semibold'>
                {t('console.promoTitle', { name: systemName })}
              </h3>
              <p className='text-muted-foreground mt-1 text-sm'>
                {t('console.promoDesc')}
              </p>
              <div className='mt-4'>
                <div className='text-muted-foreground grid grid-cols-[1.2fr_0.6fr_1.6fr_auto] gap-3 border-b pb-2 text-[11px] font-medium'>
                  <span>{t('Group')}</span>
                  <span>{t('Ratio')}</span>
                  <span className='truncate'>{t('Description')}</span>
                  <span className='text-right'>{t('Actions')}</span>
                </div>
                {groups.length === 0 ? (
                  <p className='text-muted-foreground py-6 text-center text-sm'>
                    {t('console.noGroups')}
                  </p>
                ) : (
                  <ul className='divide-border divide-y'>
                    {groups.map(([name, desc]) => (
                      <li
                        key={name}
                        className='grid grid-cols-[1.2fr_0.6fr_1.6fr_auto] items-center gap-3 py-3 text-sm'
                      >
                        <span className='text-foreground truncate font-medium'>
                          {name}
                        </span>
                        <span className='font-mono text-xs tabular-nums'>
                          {(groupRatio[name] ?? 1).toFixed(2)}x
                        </span>
                        <span className='text-muted-foreground truncate text-xs'>
                          {typeof desc === 'string' ? desc : ''}
                        </span>
                        <Link
                          to='/keys'
                          className='text-foreground/80 hover:text-foreground inline-flex items-center gap-1 text-xs font-medium underline-offset-4 hover:underline'
                        >
                          {t('console.createKey')}
                          <ArrowRight className='size-3' aria-hidden='true' />
                        </Link>
                      </li>
                    ))}
                  </ul>
                )}
              </div>
            </div>

            <div className='flex min-w-0 flex-col gap-8'>
              <div>
                <h3 className='text-base font-semibold'>
                  {t('console.guideTitle')}
                </h3>
                <ol className='divide-border mt-4 divide-y'>
                  {[
                    { to: '/keys', title: t('console.guideCreateKey') },
                    { to: '/wallet', title: t('console.guideTopUp') },
                    { to: '/docs', title: t('console.guideCall') },
                  ].map((step, index) => (
                    <li key={step.to}>
                      <Link
                        to={step.to}
                        className='group flex items-center gap-3 py-3 text-sm'
                      >
                        <span className='text-muted-foreground w-4 font-mono text-xs tabular-nums'>
                          {index + 1}
                        </span>
                        <span className='text-foreground flex-1 truncate font-medium'>
                          {step.title}
                        </span>
                        <ArrowRight
                          className='text-muted-foreground size-4 shrink-0 transition-transform group-hover:translate-x-0.5'
                          aria-hidden='true'
                        />
                      </Link>
                    </li>
                  ))}
                </ol>
              </div>

              <div>
                <h3 className='text-base font-semibold'>
                  {t('Announcements')}
                </h3>
                {noticeContent}
              </div>
            </div>
          </section>
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
