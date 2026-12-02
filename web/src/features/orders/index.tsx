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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import {
  ChevronLeft,
  ChevronRight,
  Loader2,
  RefreshCw,
  Search,
} from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { CopyButton } from '@/components/copy-button'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { getUserProfile } from '@/features/profile/api'
import {
  getDirectPayOrderStatus,
  getUserBillingHistory,
} from '@/features/wallet/api'
import { isDirectPayPayment } from '@/features/wallet/lib'
import { getPaymentMethodName } from '@/features/wallet/lib/billing'
import type { TopupRecord } from '@/features/wallet/types'
import { toIntlLocale } from '@/i18n/languages'
import { formatLocalCurrencyAmount } from '@/lib/currency'
import { formatQuota, formatTimestamp } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'

const PAGE_SIZE = 20

const STATUS_LABEL_KEYS: Record<string, string> = {
  success: 'orders.status.success',
  pending: 'orders.status.pending',
  failed: 'orders.status.failed',
  expired: 'orders.status.expired',
  refunded: 'orders.status.refunded',
}

function StatusBadge(props: { status: string }) {
  const { t } = useTranslation()
  const key = STATUS_LABEL_KEYS[props.status]
  const label = key ? t(key) : props.status || '-'

  if (props.status === 'success') {
    return <Badge>{label}</Badge>
  }
  if (props.status === 'pending') {
    return <Badge variant='warning'>{label}</Badge>
  }
  if (props.status === 'failed') {
    return <Badge variant='destructive'>{label}</Badge>
  }
  return <Badge variant='secondary'>{label}</Badge>
}

function OrderTable(props: {
  rows: TopupRecord[]
  locale?: string
  syncingTradeNo: string | null
  onSyncOrder: (tradeNo: string) => void
}) {
  const { t } = useTranslation()

  return (
    <div className='overflow-x-auto'>
      <table className='w-full min-w-[880px] border-collapse text-sm'>
        <thead>
          <tr className='text-muted-foreground border-border border-b text-left text-xs'>
            <th className='px-4 py-2.5 font-medium'>
              {t('orders.column.number')}
            </th>
            <th className='px-4 py-2.5 font-medium'>
              {t('orders.column.paid')}
            </th>
            <th className='px-4 py-2.5 font-medium'>
              {t('orders.column.quota')}
            </th>
            <th className='px-4 py-2.5 font-medium'>
              {t('orders.column.method')}
            </th>
            <th className='px-4 py-2.5 font-medium'>{t('Status')}</th>
            <th className='px-4 py-2.5 font-medium'>
              {t('orders.column.created')}
            </th>
            <th className='px-4 py-2.5 font-medium'>
              {t('orders.column.completed')}
            </th>
            <th className='px-4 py-2.5 font-medium'>{t('Actions')}</th>
          </tr>
        </thead>
        <tbody>
          {props.rows.map((row) => {
            const canSync =
              row.status === 'pending' && isDirectPayPayment(row.payment_method)
            const syncing = props.syncingTradeNo === row.trade_no
            let paidAmount = '-'
            if (typeof row.money === 'number' && !Number.isNaN(row.money)) {
              paidAmount = row.currency
                ? `${row.currency} ${row.money.toFixed(2)}`
                : formatLocalCurrencyAmount(row.money, {
                    digitsLarge: 2,
                    digitsSmall: 2,
                    abbreviate: false,
                    locale: props.locale,
                  })
            }
            return (
              <tr
                key={row.id}
                className='border-border/60 hover:bg-muted/30 border-b last:border-0'
              >
                <td className='px-4 py-2.5'>
                  <div className='flex items-center gap-1.5'>
                    <span className='text-foreground font-mono text-xs'>
                      {row.trade_no}
                    </span>
                    <CopyButton
                      value={row.trade_no}
                      variant='ghost'
                      size='icon'
                      className='text-muted-foreground size-6 shrink-0'
                    />
                  </div>
                </td>
                <td className='text-foreground px-4 py-2.5 font-medium tabular-nums'>
                  {paidAmount}
                </td>
                <td className='text-muted-foreground px-4 py-2.5 tabular-nums'>
                  {formatQuota(row.credited_quota ?? 0)}
                </td>
                <td className='text-muted-foreground px-4 py-2.5 text-xs'>
                  {row.payment_method
                    ? getPaymentMethodName(row.payment_method, t)
                    : '-'}
                </td>
                <td className='px-4 py-2.5'>
                  <StatusBadge status={row.status} />
                  {row.refund_reason ? (
                    <p className='text-muted-foreground mt-1 max-w-[14rem] text-xs'>
                      {row.refund_reason}
                      {row.refund_time
                        ? ` · ${formatTimestamp(row.refund_time)}`
                        : ''}
                    </p>
                  ) : null}
                </td>
                <td className='text-muted-foreground px-4 py-2.5 text-xs whitespace-nowrap'>
                  {row.create_time ? formatTimestamp(row.create_time) : '-'}
                </td>
                <td className='text-muted-foreground px-4 py-2.5 text-xs whitespace-nowrap'>
                  {row.complete_time ? formatTimestamp(row.complete_time) : '-'}
                </td>
                <td className='px-4 py-2.5'>
                  {canSync ? (
                    <Button
                      size='sm'
                      variant='ghost'
                      disabled={syncing}
                      onClick={() => props.onSyncOrder(row.trade_no)}
                    >
                      {syncing ? (
                        <Loader2
                          className='size-3.5 animate-spin'
                          aria-hidden='true'
                        />
                      ) : (
                        <RefreshCw className='size-3.5' aria-hidden='true' />
                      )}
                      {t('payment.direct.checkNow')}
                    </Button>
                  ) : (
                    <span className='text-muted-foreground text-xs'>—</span>
                  )}
                </td>
              </tr>
            )
          })}
        </tbody>
      </table>
    </div>
  )
}

export function Orders() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const setUser = useAuthStore((state) => state.auth.setUser)
  const [page, setPage] = useState(1)
  const [keyword, setKeyword] = useState('')
  const [searchInput, setSearchInput] = useState('')
  const [syncingTradeNo, setSyncingTradeNo] = useState<string | null>(null)

  const query = useQuery({
    queryKey: ['orders', page, keyword],
    queryFn: async () =>
      requireServerSuccess(
        await getUserBillingHistory(page, PAGE_SIZE, keyword || undefined)
      ),
  })

  const syncMutation = useMutation({
    mutationFn: async (tradeNo: string) => {
      setSyncingTradeNo(tradeNo)
      return requireServerSuccess(await getDirectPayOrderStatus(tradeNo))
    },
    onSuccess: (res) => {
      const nextStatus = res.data?.status
      if (nextStatus === 'success') {
        toast.success(t('payment.direct.paySuccess'))
        void getUserProfile()
          .then((profileRes) => {
            if (profileRes.success && profileRes.data) {
              setUser(profileRes.data)
            }
          })
          .catch(() => undefined)
      } else if (nextStatus === 'expired') {
        toast.info(t('payment.direct.orderExpired'))
      } else if (nextStatus === 'failed') {
        toast.error(t('orders.status.failed'))
      } else {
        toast.info(t('payment.direct.stillPending'))
      }
      void queryClient.invalidateQueries({ queryKey: ['orders'] })
    },
    onError: (error) => handleServerError(error),
    onSettled: () => setSyncingTradeNo(null),
  })

  const rows = query.data?.data?.items ?? []
  const total = query.data?.data?.total ?? 0
  const pageCount = Math.max(1, Math.ceil(total / PAGE_SIZE))

  let body: ReactNode
  if (query.isLoading) {
    body = (
      <div className='space-y-2 p-4'>
        <Skeleton className='h-8 w-full' />
        <Skeleton className='h-8 w-full' />
        <Skeleton className='h-8 w-full' />
      </div>
    )
  } else if (query.isError) {
    body = <ErrorState onRetry={() => void query.refetch()} />
  } else if (rows.length === 0) {
    body = (
      <div className='text-muted-foreground flex flex-col items-center justify-center gap-2 px-4 py-16 text-sm'>
        <span>{t('orders.empty')}</span>
        <Button size='sm' variant='outline' render={<Link to='/wallet' />}>
          {t('Recharge')}
        </Button>
      </div>
    )
  } else {
    body = (
      <OrderTable
        rows={rows}
        locale={locale}
        syncingTradeNo={syncingTradeNo}
        onSyncOrder={(tradeNo) => syncMutation.mutate(tradeNo)}
      />
    )
  }

  const submitSearch = () => {
    setPage(1)
    setKeyword(searchInput.trim())
  }

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('My Orders')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <div className='flex items-center gap-2'>
          <div className='relative'>
            <Search
              className='text-muted-foreground pointer-events-none absolute top-1/2 left-2.5 size-3.5 -translate-y-1/2'
              aria-hidden='true'
            />
            <Input
              value={searchInput}
              onChange={(event) => setSearchInput(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === 'Enter') submitSearch()
              }}
              placeholder={t('orders.searchPlaceholder')}
              aria-label={t('orders.searchPlaceholder')}
              className='h-8 w-56 pl-8'
            />
          </div>
          <Button
            size='sm'
            variant='outline'
            className='h-8'
            onClick={submitSearch}
          >
            {t('Search')}
          </Button>
        </div>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='bg-card border-border overflow-hidden rounded-xl border'>
          {body}

          <div className='border-border text-muted-foreground flex flex-wrap items-center justify-between gap-3 border-t px-4 py-3 text-xs'>
            <span>
              {t('orders.summary', {
                from: total === 0 ? 0 : (page - 1) * PAGE_SIZE + 1,
                to: Math.min(page * PAGE_SIZE, total),
                total,
              })}
            </span>
            <div className='flex items-center gap-1'>
              <Button
                size='icon-sm'
                variant='ghost'
                disabled={page <= 1}
                onClick={() => setPage((current) => Math.max(1, current - 1))}
                aria-label={t('Previous page')}
              >
                <ChevronLeft aria-hidden='true' />
              </Button>
              <span className='px-2 tabular-nums'>
                {page} / {pageCount}
              </span>
              <Button
                size='icon-sm'
                variant='ghost'
                disabled={page >= pageCount}
                onClick={() =>
                  setPage((current) => Math.min(pageCount, current + 1))
                }
                aria-label={t('Next page')}
              >
                <ChevronRight aria-hidden='true' />
              </Button>
            </div>
          </div>
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
