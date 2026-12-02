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
import { FileCheck2 } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Skeleton } from '@/components/ui/skeleton'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { toIntlLocale } from '@/i18n/languages'
import { formatLocalCurrencyAmount } from '@/lib/currency'
import { formatTimestamp } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import {
  cancelInvoice,
  createInvoice,
  getInvoices,
  getInvoiceSummary,
  updateInvoiceStatus,
} from './api'

const PAGE_SIZE = 20

function InvoiceStatusBadge(props: { status: string }) {
  const { t } = useTranslation()
  if (props.status === 'issued') {
    return <Badge>{t('invoices.status.issued')}</Badge>
  }
  if (props.status === 'rejected') {
    return <Badge variant='destructive'>{t('invoices.status.rejected')}</Badge>
  }
  return <Badge variant='warning'>{t('invoices.status.pending')}</Badge>
}

export function Invoices() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const user = useAuthStore((state) => state.auth.user)
  const isAdmin = (user?.role ?? 0) >= ROLE.ADMIN
  const [scope, setScope] = useState<'mine' | 'all'>('mine')
  const [statusFilter, setStatusFilter] = useState('')
  const [page, setPage] = useState(1)
  const [amount, setAmount] = useState('')
  const [title, setTitle] = useState('')
  const [taxNo, setTaxNo] = useState('')
  const [email, setEmail] = useState('')
  const [remark, setRemark] = useState('')

  const showAll = scope === 'all' && isAdmin
  const summaryQuery = useQuery({
    queryKey: ['invoices', 'summary'],
    queryFn: getInvoiceSummary,
  })
  const listQuery = useQuery({
    queryKey: ['invoices', scope, statusFilter, page],
    queryFn: () =>
      getInvoices(page, PAGE_SIZE, {
        all: showAll,
        status: showAll && statusFilter ? statusFilter : undefined,
      }),
  })

  const summary = summaryQuery.data
  const availableAmount = summary?.available_amount ?? 0
  const rows = listQuery.data?.items ?? []
  const total = listQuery.data?.total ?? 0
  const pageCount = Math.max(1, Math.ceil(total / PAGE_SIZE))
  const parsedAmount = Number(amount) || 0
  const exceedsAvailable =
    summary !== undefined && parsedAmount > availableAmount + 0.001

  const invalidate = () => {
    void queryClient.invalidateQueries({ queryKey: ['invoices'] })
  }

  const createMutation = useMutation({
    mutationFn: () =>
      createInvoice({
        amount: parsedAmount,
        title,
        tax_no: taxNo,
        email,
        remark,
      }),
    onSuccess: () => {
      toast.success(t('invoices.submitted'))
      setAmount('')
      setTitle('')
      setTaxNo('')
      setEmail('')
      setRemark('')
      invalidate()
    },
    onError: (error) => handleServerError(error),
  })

  const cancelMutation = useMutation({
    mutationFn: (id: number) => cancelInvoice(id),
    onSuccess: () => {
      toast.success(t('invoices.cancelled'))
      invalidate()
    },
    onError: (error) => handleServerError(error),
  })

  const statusMutation = useMutation({
    mutationFn: (input: { id: number; status: string }) =>
      updateInvoiceStatus(input.id, input.status),
    onSuccess: () => invalidate(),
    onError: (error) => handleServerError(error),
  })

  const formatAmount = (value: number) =>
    formatLocalCurrencyAmount(value, {
      digitsLarge: 2,
      digitsSmall: 2,
      abbreviate: false,
      locale,
    })

  let listBody
  if (listQuery.isLoading) {
    listBody = (
      <div className='space-y-2 p-4'>
        <Skeleton className='h-8 w-full' />
        <Skeleton className='h-8 w-full' />
      </div>
    )
  } else if (listQuery.isError) {
    listBody = <ErrorState onRetry={() => void listQuery.refetch()} />
  } else if (rows.length === 0) {
    listBody = (
      <p className='text-muted-foreground px-4 py-16 text-center text-sm'>
        {t('invoices.empty')}
      </p>
    )
  } else {
    listBody = (
      <div className='overflow-x-auto'>
        <table className='w-full min-w-[900px] border-collapse text-sm'>
          <thead>
            <tr className='text-muted-foreground border-border border-b text-left text-xs'>
              {showAll && (
                <th className='px-4 py-2.5 font-medium'>{t('User')}</th>
              )}
              <th className='px-4 py-2.5 font-medium'>
                {t('invoices.amount')}
              </th>
              <th className='px-4 py-2.5 font-medium'>
                {t('invoices.titleCol')}
              </th>
              <th className='px-4 py-2.5 font-medium'>{t('invoices.taxNo')}</th>
              <th className='px-4 py-2.5 font-medium'>{t('invoices.email')}</th>
              <th className='px-4 py-2.5 font-medium'>{t('Remark')}</th>
              <th className='px-4 py-2.5 font-medium'>{t('Status')}</th>
              <th className='px-4 py-2.5 font-medium'>
                {t('tickets.createdAt')}
              </th>
              <th className='px-4 py-2.5 font-medium'>{t('Actions')}</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((row) => (
              <tr
                key={row.id}
                className='border-border/60 border-b last:border-0'
              >
                {showAll && (
                  <td className='text-muted-foreground px-4 py-2.5 text-xs'>
                    {row.username || `#${row.user_id}`}
                  </td>
                )}
                <td className='text-foreground px-4 py-2.5 font-medium tabular-nums'>
                  {formatAmount(row.amount)}
                </td>
                <td className='text-foreground px-4 py-2.5'>{row.title}</td>
                <td className='text-muted-foreground px-4 py-2.5 font-mono text-xs'>
                  {row.tax_no || '-'}
                </td>
                <td className='text-muted-foreground px-4 py-2.5 text-xs'>
                  {row.email || '-'}
                </td>
                <td
                  className='text-muted-foreground max-w-[200px] truncate px-4 py-2.5 text-xs'
                  title={row.remark || undefined}
                >
                  {row.remark || '-'}
                </td>
                <td className='px-4 py-2.5'>
                  <InvoiceStatusBadge status={row.status} />
                </td>
                <td className='text-muted-foreground px-4 py-2.5 text-xs whitespace-nowrap'>
                  {formatTimestamp(row.created_at)}
                </td>
                <td className='px-4 py-2.5'>
                  <div className='flex gap-2'>
                    {showAll && (
                      <>
                        <Button
                          size='sm'
                          variant='outline'
                          disabled={
                            row.status !== 'pending' || statusMutation.isPending
                          }
                          onClick={() =>
                            statusMutation.mutate({
                              id: row.id,
                              status: 'issued',
                            })
                          }
                        >
                          {t('invoices.markIssued')}
                        </Button>
                        <Button
                          size='sm'
                          variant='ghost'
                          disabled={
                            row.status !== 'pending' || statusMutation.isPending
                          }
                          onClick={() =>
                            statusMutation.mutate({
                              id: row.id,
                              status: 'rejected',
                            })
                          }
                        >
                          {t('invoices.markRejected')}
                        </Button>
                      </>
                    )}
                    {!showAll && row.status === 'pending' && (
                      <Button
                        size='sm'
                        variant='ghost'
                        disabled={cancelMutation.isPending}
                        onClick={() => cancelMutation.mutate(row.id)}
                      >
                        {t('Cancel')}
                      </Button>
                    )}
                    {!showAll && row.status !== 'pending' && (
                      <span className='text-muted-foreground text-xs'>—</span>
                    )}
                  </div>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    )
  }

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Invoice Requests')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        {isAdmin && (
          <div className='flex flex-wrap items-center gap-2'>
            <Tabs
              value={scope}
              onValueChange={(value) => {
                setScope(value as 'mine' | 'all')
                setPage(1)
              }}
            >
              <TabsList>
                <TabsTrigger value='mine'>{t('tickets.mine')}</TabsTrigger>
                <TabsTrigger value='all'>{t('invoices.all')}</TabsTrigger>
              </TabsList>
            </Tabs>
            {showAll && (
              <NativeSelect
                value={statusFilter}
                onChange={(event) => {
                  setStatusFilter(event.target.value)
                  setPage(1)
                }}
                aria-label={t('Status')}
                className='h-8 w-32 text-xs'
              >
                <NativeSelectOption value=''>{t('All')}</NativeSelectOption>
                <NativeSelectOption value='pending'>
                  {t('invoices.status.pending')}
                </NativeSelectOption>
                <NativeSelectOption value='issued'>
                  {t('invoices.status.issued')}
                </NativeSelectOption>
                <NativeSelectOption value='rejected'>
                  {t('invoices.status.rejected')}
                </NativeSelectOption>
              </NativeSelect>
            )}
          </div>
        )}
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='space-y-4'>
          <div className='grid gap-3 sm:grid-cols-3'>
            {[
              {
                label: t('invoices.totalPaid'),
                value: formatAmount(summary?.total_paid ?? 0),
              },
              {
                label: t('invoices.usedAmount'),
                value: formatAmount(summary?.used_amount ?? 0),
              },
              {
                label: t('invoices.availableAmount'),
                value: formatAmount(availableAmount),
              },
            ].map((card) => (
              <div
                key={card.label}
                className='bg-card border-border rounded-xl border p-4'
              >
                <p className='text-muted-foreground text-xs'>{card.label}</p>
                {summaryQuery.isLoading ? (
                  <Skeleton className='mt-2 h-7 w-24' />
                ) : (
                  <p className='text-foreground mt-1 text-xl font-bold tabular-nums'>
                    {card.value}
                  </p>
                )}
              </div>
            ))}
          </div>

          <section className='bg-card border-border rounded-xl border p-5'>
            <h2 className='text-foreground flex items-center gap-2 text-sm font-semibold'>
              <FileCheck2 className='text-primary size-4' aria-hidden='true' />
              {t('invoices.formTitle')}
            </h2>
            <p className='text-muted-foreground mt-1 text-xs'>
              {t('invoices.formDesc')}
            </p>
            <div className='mt-3 grid gap-2 sm:grid-cols-2'>
              <Input
                value={amount}
                onChange={(event) => setAmount(event.target.value)}
                inputMode='decimal'
                placeholder={t('invoices.amount')}
                aria-label={t('invoices.amount')}
                aria-invalid={exceedsAvailable || undefined}
              />
              <Input
                value={title}
                onChange={(event) => setTitle(event.target.value)}
                placeholder={t('invoices.titlePlaceholder')}
                aria-label={t('invoices.titleCol')}
                maxLength={200}
              />
              <Input
                value={taxNo}
                onChange={(event) => setTaxNo(event.target.value)}
                placeholder={t('invoices.taxNoPlaceholder')}
                aria-label={t('invoices.taxNo')}
                maxLength={64}
              />
              <Input
                value={email}
                onChange={(event) => setEmail(event.target.value)}
                type='email'
                placeholder={t('invoices.emailPlaceholder')}
                aria-label={t('invoices.email')}
                maxLength={128}
              />
            </div>
            <Textarea
              value={remark}
              onChange={(event) => setRemark(event.target.value)}
              placeholder={t('invoices.remarkPlaceholder')}
              aria-label={t('invoices.remarkPlaceholder')}
              rows={2}
              maxLength={1000}
              className='mt-2'
            />
            {exceedsAvailable && (
              <p className='text-destructive mt-2 text-xs'>
                {t('Requested amount exceeds available invoiceable balance')}
              </p>
            )}
            <div className='mt-3 flex flex-wrap items-center gap-2'>
              <Button
                disabled={
                  createMutation.isPending ||
                  parsedAmount <= 0 ||
                  exceedsAvailable ||
                  !title.trim()
                }
                onClick={() => createMutation.mutate()}
              >
                {t('invoices.submit')}
              </Button>
              {availableAmount > 0 && (
                <Button
                  type='button'
                  variant='ghost'
                  size='sm'
                  onClick={() => setAmount(availableAmount.toFixed(2))}
                >
                  {t('invoices.useAvailable')}
                </Button>
              )}
            </div>
          </section>

          <div className='bg-card border-border overflow-hidden rounded-xl border'>
            {listBody}
            <div className='border-border text-muted-foreground flex items-center justify-between gap-3 border-t px-4 py-3 text-xs'>
              <span>
                {t('orders.summary', {
                  from: total === 0 ? 0 : (page - 1) * PAGE_SIZE + 1,
                  to: Math.min(page * PAGE_SIZE, total),
                  total,
                })}
              </span>
              <div className='flex items-center gap-2'>
                <Button
                  size='sm'
                  variant='ghost'
                  disabled={page <= 1}
                  onClick={() => setPage((current) => Math.max(1, current - 1))}
                >
                  {t('Previous page')}
                </Button>
                <span className='tabular-nums'>
                  {page} / {pageCount}
                </span>
                <Button
                  size='sm'
                  variant='ghost'
                  disabled={page >= pageCount}
                  onClick={() =>
                    setPage((current) => Math.min(pageCount, current + 1))
                  }
                >
                  {t('Next page')}
                </Button>
              </div>
            </div>
          </div>
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
