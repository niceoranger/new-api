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
  ArrowRight,
  BookOpen,
  CircleDollarSign,
  Coins,
  CreditCard,
  KeyRound,
  Layers,
  Megaphone,
  Send,
  Sparkles,
  type LucideIcon,
} from 'lucide-react'
import { useMemo, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { getApiKeys } from '@/features/keys/api'
import { usePricingData } from '@/features/pricing/hooks'
import { useSystemConfig } from '@/hooks/use-system-config'
import { api } from '@/lib/api'
import { formatNumber, formatPercent, formatQuota } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

interface QuotaDataPoint {
  created_at: number
  count?: number
  quota?: number
  token_used?: number
}

const DAY_MS = 24 * 60 * 60 * 1000
const STATS_DAYS = 30

/** Daily aggregates for the last N days, used for today's and the period totals */
async function fetchQuotaSeries(): Promise<QuotaDataPoint[]> {
  const now = Date.now()
  const res = await api.get<{ success: boolean; data?: QuotaDataPoint[] }>(
    '/api/data/self',
    {
      params: {
        start_timestamp: Math.floor((now - STATS_DAYS * DAY_MS) / 1000),
        end_timestamp: Math.floor(now / 1000),
        default_time: 'hour',
      },
    }
  )
  return res.data?.data ?? []
}

interface ChannelHealthRow {
  id: number
  name: string
  status: number
  response_time: number
  requests: number
  successes: number
}

async function fetchChannelHealth(): Promise<ChannelHealthRow[]> {
  const res = await api.get<{ success: boolean; data?: ChannelHealthRow[] }>(
    '/api/channels/status',
    { disableDuplicate: true }
  )
  return res.data?.data ?? []
}

async function fetchNotice(): Promise<string> {
  const res = await api.get<string | { data?: string }>('/api/notice')
  const payload = res.data
  if (typeof payload === 'string') return payload
  return payload?.data ?? ''
}

interface MetricCard {
  icon: LucideIcon
  label: string
  value: ReactNode
  hint: string
  action?: { label: string; to: string }
  loading?: boolean
}

function MetricTile(props: { metric: MetricCard }) {
  const metric = props.metric
  const Icon = metric.icon

  return (
    <div className='bg-card border-border flex min-w-0 flex-col gap-2 rounded-xl border p-4'>
      <div className='text-muted-foreground flex items-center gap-2 text-xs'>
        <span className='bg-primary/12 text-primary flex size-7 items-center justify-center rounded-lg'>
          <Icon className='size-4' aria-hidden='true' />
        </span>
        <span className='truncate'>{metric.label}</span>
      </div>
      {metric.loading ? (
        <Skeleton className='h-7 w-20' />
      ) : (
        <p className='text-foreground truncate text-[22px] leading-tight font-bold tabular-nums'>
          {metric.value}
        </p>
      )}
      <div className='text-muted-foreground/80 flex items-center justify-between gap-2 text-[11px]'>
        <span className='truncate'>{metric.hint}</span>
        {metric.action && (
          <Link
            to={metric.action.to}
            className='text-primary shrink-0 font-medium hover:underline'
          >
            {metric.action.label}
          </Link>
        )}
      </div>
    </div>
  )
}

export function ConsoleOverview() {
  const { t } = useTranslation()
  const user = useAuthStore((state) => state.auth.user)
  const { systemName } = useSystemConfig()
  const { usableGroup, groupRatio } = usePricingData()

  const keysQuery = useQuery({
    queryKey: ['overview', 'key-count'],
    queryFn: () => getApiKeys({ p: 1, size: 1 }),
  })
  const statsQuery = useQuery({
    queryKey: ['overview', 'stats'],
    queryFn: fetchQuotaSeries,
  })
  const noticeQuery = useQuery({
    queryKey: ['overview', 'notice'],
    queryFn: fetchNotice,
  })

  const healthQuery = useQuery({
    queryKey: ['overview', 'channel-health'],
    queryFn: fetchChannelHealth,
  })

  const health = useMemo(() => {
    const rows = healthQuery.data ?? []
    const active = rows.filter((row) => row.status === 1)
    const requests = rows.reduce((sum, row) => sum + row.requests, 0)
    const successes = rows.reduce((sum, row) => sum + row.successes, 0)
    const latencies = active
      .map((row) => row.response_time)
      .filter((value) => value > 0)
    return {
      total: rows.length,
      active: active.length,
      successRate: requests > 0 ? (successes / requests) * 100 : null,
      avgLatency:
        latencies.length > 0
          ? latencies.reduce((sum, value) => sum + value, 0) / latencies.length
          : null,
    }
  }, [healthQuery.data])

  const stats = useMemo(() => {
    const points = statsQuery.data ?? []
    const startOfToday = new Date().setHours(0, 0, 0, 0)
    const today = points.filter(
      (point) => point.created_at * 1000 >= startOfToday
    )
    const sum = (
      rows: QuotaDataPoint[],
      pick: (row: QuotaDataPoint) => number
    ) => rows.reduce((total, row) => total + pick(row), 0)
    return {
      todayRequests: sum(today, (row) => row.count ?? 0),
      todayQuota: sum(today, (row) => row.quota ?? 0),
      todayTokens: sum(today, (row) => row.token_used ?? 0),
      periodRequests: sum(points, (row) => row.count ?? 0),
      periodQuota: sum(points, (row) => row.quota ?? 0),
    }
  }, [statsQuery.data])

  const keyCount = keysQuery.data?.data?.total ?? 0
  const groups = Object.entries(usableGroup)

  const metrics: MetricCard[] = [
    {
      icon: CircleDollarSign,
      label: t('Balance'),
      value: formatQuota(user?.quota ?? 0),
      hint: t('console.availableBalance'),
      action: { label: t('Recharge'), to: '/wallet' },
    },
    {
      icon: KeyRound,
      label: t('API Keys'),
      value: formatNumber(keyCount),
      hint: t('console.keysCreated'),
      action: { label: t('Manage'), to: '/keys' },
      loading: keysQuery.isLoading,
    },
    {
      icon: Send,
      label: t('console.todayRequests'),
      value: formatNumber(stats.todayRequests),
      hint: `${t('Total')} ${formatNumber(stats.periodRequests)} · ${STATS_DAYS}D`,
      loading: statsQuery.isLoading,
    },
    {
      icon: CreditCard,
      label: t('console.todayCost'),
      value: formatQuota(stats.todayQuota),
      hint: `${t('Total')} ${formatQuota(stats.periodQuota)}`,
      loading: statsQuery.isLoading,
    },
    {
      icon: Coins,
      label: t('console.todayTokens'),
      value: formatNumber(stats.todayTokens),
      hint: t('console.tokenHint'),
      loading: statsQuery.isLoading,
    },
    {
      icon: Layers,
      label: t('Group'),
      value: user?.group ?? '-',
      hint: t('console.currentGroup'),
    },
  ]

  const noticeText = (noticeQuery.data ?? '').trim()
  let noticeContent: ReactNode
  if (noticeQuery.isLoading) {
    noticeContent = <Skeleton className='mt-3 h-16 w-full' />
  } else if (noticeText) {
    noticeContent = (
      <p className='text-muted-foreground mt-3 line-clamp-[12] text-xs leading-relaxed whitespace-pre-line'>
        {noticeText}
      </p>
    )
  } else {
    noticeContent = (
      <p className='text-muted-foreground mt-3 text-xs'>
        {t('console.noNotices')}
      </p>
    )
  }

  return (
    <div className='space-y-4'>
      <div className='grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-6'>
        {metrics.map((metric) => (
          <MetricTile key={metric.label} metric={metric} />
        ))}
      </div>

      <div className='grid gap-4 xl:grid-cols-[minmax(0,1fr)_340px]'>
        <div className='space-y-4'>
          <section className='bg-card border-border rounded-xl border p-5'>
            <div className='flex flex-wrap items-start justify-between gap-3'>
              <div className='min-w-0'>
                <h2 className='text-foreground text-lg font-semibold'>
                  {t('console.promoTitle', { name: systemName })}
                </h2>
                <p className='text-muted-foreground mt-1 text-sm'>
                  {t('console.promoDesc')}
                </p>
              </div>
              <Button className='shrink-0 gap-1.5' render={<Link to='/keys' />}>
                <Sparkles className='size-4' aria-hidden='true' />
                {t('Create API Key')}
              </Button>
            </div>

            <div className='border-border mt-4 rounded-lg border'>
              <div className='text-muted-foreground bg-muted/40 grid grid-cols-[1.2fr_0.6fr_1.6fr_auto] gap-3 px-4 py-2 text-[11px] font-medium'>
                <span>{t('Group')}</span>
                <span>{t('Ratio')}</span>
                <span className='truncate'>{t('Description')}</span>
                <span className='text-right'>{t('Actions')}</span>
              </div>
              {groups.length === 0 ? (
                <p className='text-muted-foreground px-4 py-6 text-center text-sm'>
                  {t('console.noGroups')}
                </p>
              ) : (
                <ul className='divide-border divide-y'>
                  {groups.map(([name, desc]) => (
                    <li
                      key={name}
                      className='grid grid-cols-[1.2fr_0.6fr_1.6fr_auto] items-center gap-3 px-4 py-2.5 text-sm'
                    >
                      <span className='text-foreground truncate font-medium'>
                        {name}
                      </span>
                      <span className='text-primary font-mono text-xs'>
                        {(groupRatio[name] ?? 1).toFixed(2)}x
                      </span>
                      <span className='text-muted-foreground truncate text-xs'>
                        {typeof desc === 'string' ? desc : ''}
                      </span>
                      <Link
                        to='/keys'
                        className='text-primary inline-flex items-center gap-1 text-xs font-medium hover:underline'
                      >
                        {t('console.createKey')}
                        <ArrowRight className='size-3' aria-hidden='true' />
                      </Link>
                    </li>
                  ))}
                </ul>
              )}
            </div>
          </section>

          <section className='bg-card border-border rounded-xl border p-4'>
            <div className='grid gap-3 sm:grid-cols-3'>
              {[
                {
                  label: t('console.health.serving'),
                  value:
                    health.total > 0 ? `${health.active}/${health.total}` : '—',
                },
                {
                  label: t('console.health.success'),
                  value:
                    health.successRate === null
                      ? '—'
                      : formatPercent(health.successRate),
                },
                {
                  label: t('console.health.latency'),
                  value:
                    health.avgLatency === null
                      ? '—'
                      : `${health.avgLatency.toFixed(0)} ms`,
                },
              ].map((item) => (
                <div key={item.label}>
                  <p className='text-muted-foreground text-xs'>{item.label}</p>
                  <p className='text-foreground mt-1 text-xl font-bold tabular-nums'>
                    {item.value}
                  </p>
                </div>
              ))}
            </div>
            <p className='text-muted-foreground/70 mt-3 text-[11px]'>
              {t('console.health.hint')}
            </p>
          </section>
        </div>

        <div className='space-y-4'>
          <section className='bg-card border-border rounded-xl border p-5'>
            <h2 className='text-foreground flex items-center gap-2 text-sm font-semibold'>
              <Megaphone className='text-primary size-4' aria-hidden='true' />
              {t('Announcements')}
            </h2>
            {noticeContent}
          </section>

          <section className='bg-card border-border rounded-xl border p-5'>
            <h2 className='text-foreground flex items-center gap-2 text-sm font-semibold'>
              <BookOpen className='text-primary size-4' aria-hidden='true' />
              {t('console.guideTitle')}
            </h2>
            <ol className='mt-3 space-y-3'>
              {[
                { to: '/keys', title: t('console.guideCreateKey') },
                { to: '/wallet', title: t('console.guideTopUp') },
                { to: '/docs', title: t('console.guideCall') },
              ].map((step, index) => (
                <li key={step.to} className='flex items-center gap-3'>
                  <span className='bg-primary/12 text-primary flex size-6 shrink-0 items-center justify-center rounded-full text-[11px] font-semibold'>
                    {index + 1}
                  </span>
                  <Link
                    to={step.to}
                    className='text-foreground/90 hover:text-primary flex min-w-0 flex-1 items-center justify-between gap-2 text-sm'
                  >
                    <span className='truncate'>{step.title}</span>
                    <ArrowRight
                      className='size-3.5 shrink-0'
                      aria-hidden='true'
                    />
                  </Link>
                </li>
              ))}
            </ol>
          </section>
        </div>
      </div>
    </div>
  )
}
