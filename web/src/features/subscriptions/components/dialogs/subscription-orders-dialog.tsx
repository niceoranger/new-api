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
import type { ColumnDef } from '@tanstack/react-table'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { CopyButton } from '@/components/copy-button'
import {
  DataTablePagination,
  DataTableView,
  useDataTable,
} from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import {
  getPaymentMethodName,
  STATUS_CONFIG,
} from '@/features/wallet/lib/billing'
import { toIntlLocale } from '@/i18n/languages'
import { requireServerSuccess } from '@/lib/server-error-message'

import { completeSubscriptionOrder, getSubscriptionOrders } from '../../api'
import { formatPlanPrice, formatTimestamp } from '../../lib'
import type { SubscriptionOrder } from '../../types'

const statuses = {
  paid_pending_review: {
    label: 'Payment received, awaiting review',
    variant: 'warning',
  },
  ...STATUS_CONFIG,
} as const

export function SubscriptionOrdersDialog() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const client = useQueryClient()
  const [open, setOpen] = useState(false)
  const [status, setStatus] = useState('')
  const [pagination, setPagination] = useState({ pageIndex: 0, pageSize: 10 })
  const [selected, setSelected] = useState<SubscriptionOrder | null>(null)
  const orders = useQuery({
    enabled: open,
    queryKey: ['admin-subscription-orders', pagination, status],
    queryFn: async () =>
      requireServerSuccess(
        await getSubscriptionOrders(
          pagination.pageIndex + 1,
          pagination.pageSize,
          status
        )
      ).data,
  })
  const complete = useMutation({
    mutationFn: async (order: SubscriptionOrder) =>
      requireServerSuccess(await completeSubscriptionOrder(order)),
    onSuccess: () => toast.success(t('Order completed successfully')),
    onSettled: () => {
      // A late payment can move to review even if fulfillment fails.
      setSelected(null)
      return client.invalidateQueries({
        queryKey: ['admin-subscription-orders'],
      })
    },
  })

  const columns: ColumnDef<SubscriptionOrder>[] = [
    {
      accessorKey: 'trade_no',
      header: t('orders.column.number'),
      cell: ({ row }) => (
        <>
          <div className='flex items-center gap-1'>
            <code>{row.original.trade_no}</code>
            <CopyButton value={row.original.trade_no} className='size-6' />
          </div>
          <div className='text-muted-foreground' data-table-text='secondary'>
            {formatTimestamp(row.original.create_time)}
          </div>
        </>
      ),
    },
    { accessorKey: 'user_id', header: t('User ID') },
    { accessorKey: 'plan_id', header: t('Plan ID') },
    {
      accessorKey: 'money',
      header: t('Amount'),
      cell: ({ row }) =>
        formatPlanPrice(row.original.money, row.original.currency, locale),
    },
    {
      accessorKey: 'payment_method',
      header: t('Payment Method'),
      cell: ({ row }) =>
        getPaymentMethodName(
          row.original.payment_method || row.original.payment_provider,
          t
        ),
    },
    {
      accessorKey: 'status',
      header: t('Status'),
      cell: ({ row }) => {
        const config = statuses[row.original.status]
        return (
          <StatusBadge
            label={config ? t(config.label) : row.original.status}
            variant={config?.variant}
            copyable={false}
          />
        )
      },
    },
    {
      id: 'actions',
      header: t('Actions'),
      cell: ({ row }) => {
        const order = row.original
        if (
          !['pending', 'expired', 'paid_pending_review'].includes(order.status)
        ) {
          return null
        }
        return (
          <Button
            size='sm'
            variant='outline'
            disabled={complete.isPending || orders.isFetching}
            onClick={() => setSelected(order)}
          >
            {t('Complete Order')}
          </Button>
        )
      },
    },
  ]
  const { table } = useDataTable({
    columns,
    data: orders.data?.items ?? [],
    manualPagination: true,
    pagination,
    onPaginationChange: setPagination,
    totalCount: orders.data?.total ?? 0,
    getRowId: (order) => order.trade_no,
  })

  return (
    <Dialog
      open={open}
      onOpenChange={setOpen}
      trigger={
        <Button size='sm' variant='outline'>
          {t('Subscription Orders')}
        </Button>
      }
      title={t('Subscription Orders')}
      contentClassName='sm:max-w-6xl'
      bodyClassName='space-y-3'
      footer={<DataTablePagination compact table={table} />}
    >
      <NativeSelect
        aria-label={t('Status')}
        value={status}
        className='max-w-full'
        onChange={(event) => {
          setStatus(event.target.value)
          table.setPageIndex(0)
        }}
      >
        <NativeSelectOption value=''>{t('All Status')}</NativeSelectOption>
        {Object.entries(statuses).map(([value, config]) => (
          <NativeSelectOption key={value} value={value}>
            {t(config.label)}
          </NativeSelectOption>
        ))}
      </NativeSelect>
      {orders.isError ? (
        <ErrorState onRetry={() => void orders.refetch()} />
      ) : (
        <DataTableView
          table={table}
          isLoading={orders.isLoading}
          emptyContent={t('orders.empty')}
        />
      )}
      {selected && (
        <ConfirmDialog
          open
          title={t('Complete Order')}
          onOpenChange={(next) =>
            !next && !complete.isPending && setSelected(null)
          }
          desc={
            selected.status === 'paid_pending_review'
              ? t(
                  'This payment was received. Activate the subscription and override the purchase limit for order {{order}}?',
                  { order: selected.trade_no }
                )
              : t(
                  'Verify that payment for order {{order}} was received before activating the subscription.',
                  { order: selected.trade_no }
                )
          }
          confirmText={t('Confirm')}
          destructive={selected.status === 'paid_pending_review'}
          isLoading={complete.isPending}
          handleConfirm={() => complete.mutate(selected)}
        />
      )}
    </Dialog>
  )
}
