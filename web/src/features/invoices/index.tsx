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
import { useEffect, useMemo, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Skeleton } from '@/components/ui/skeleton'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { hasPermission } from '@/lib/admin-permissions'
import { formatTimestamp } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { getSafeHttpUrl } from '@/lib/url'
import { useAuthStore } from '@/stores/auth-store'

import {
  cancelInvoice,
  createInvoice,
  getInvoices,
  getInvoiceSummary,
  updateInvoiceStatus,
  type InvoiceRequest,
} from './api'

const PAGE_SIZE = 20

const INVOICE_TYPES = ['personal', 'company_normal', 'company_special'] as const

type InvoiceType = (typeof INVOICE_TYPES)[number]

function InvoiceStatusBadge(props: { status: string }) {
  const { t } = useTranslation()
  if (props.status === 'issued') {
    return <Badge>{t('invoices.status.issued')}</Badge>
  }
  if (props.status === 'rejected') {
    return <Badge variant='destructive'>{t('invoices.status.rejected')}</Badge>
  }
  if (props.status === 'voided') {
    return <Badge variant='outline'>{t('invoices.status.voided')}</Badge>
  }
  if (props.status === 'cancelled') {
    return <Badge variant='secondary'>{t('invoices.status.cancelled')}</Badge>
  }
  return <Badge variant='warning'>{t('invoices.status.pending')}</Badge>
}

export function Invoices() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const user = useAuthStore((state) => state.auth.user)
  const canReadAll = hasPermission(user, 'invoice', 'read')
  const canReview = hasPermission(user, 'invoice', 'write')
  const [scope, setScope] = useState<'mine' | 'all'>('mine')
  const [statusFilter, setStatusFilter] = useState('')
  const [page, setPage] = useState(1)
  const [amount, setAmount] = useState('')
  const [currency, setCurrency] = useState('')
  const [invoiceType, setInvoiceType] = useState<InvoiceType>('personal')
  const [title, setTitle] = useState('')
  const [taxNo, setTaxNo] = useState('')
  const [companyAddress, setCompanyAddress] = useState('')
  const [companyPhone, setCompanyPhone] = useState('')
  const [bankName, setBankName] = useState('')
  const [bankAccount, setBankAccount] = useState('')
  const [email, setEmail] = useState(() => user?.email ?? '')
  const [remark, setRemark] = useState('')
  const [cancelTargetId, setCancelTargetId] = useState<number | null>(null)

  const [reviewRow, setReviewRow] = useState<InvoiceRequest | null>(null)
  const [reviewStatus, setReviewStatus] = useState<
    'issued' | 'rejected' | 'voided'
  >('issued')
  const [invoiceNo, setInvoiceNo] = useState('')
  const [fileUrl, setFileUrl] = useState('')
  const [rejectReason, setRejectReason] = useState('')

  const showAll = scope === 'all' && canReadAll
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

  const summaries = useMemo(() => summaryQuery.data ?? [], [summaryQuery.data])
  const summary = summaries.find((item) => item.currency === currency)
  const availableAmount = summary?.available_amount ?? 0
  const rows = listQuery.data?.items ?? []
  const total = listQuery.data?.total ?? 0
  const pageCount = Math.max(1, Math.ceil(total / PAGE_SIZE))
  const parsedAmount = Number(amount) || 0
  const exceedsAvailable =
    summary !== undefined && parsedAmount > availableAmount + 0.001
  const companyInvoice = invoiceType !== 'personal'
  const specialVatInvoice = invoiceType === 'company_special'
  const missingSpecialVatFields =
    specialVatInvoice &&
    (!companyAddress.trim() ||
      !companyPhone.trim() ||
      !bankName.trim() ||
      !bankAccount.trim())

  useEffect(() => {
    if (!email && user?.email) {
      setEmail(user.email)
    }
  }, [email, user?.email])

  useEffect(() => {
    if (summaries.length === 0) return
    if (!summaries.some((item) => item.currency === currency)) {
      setCurrency(summaries[0].currency)
    }
  }, [currency, summaries])

  const formatAmount = (value: number, code: string) =>
    code ? `${code} ${value.toFixed(2)}` : value.toFixed(2)

  const invalidate = () => {
    void queryClient.invalidateQueries({ queryKey: ['invoices'] })
  }

  const createMutation = useMutation({
    mutationFn: () =>
      createInvoice({
        amount: parsedAmount,
        currency,
        invoice_type: invoiceType,
        title,
        tax_no: taxNo,
        company_address: specialVatInvoice ? companyAddress : '',
        company_phone: specialVatInvoice ? companyPhone : '',
        bank_name: specialVatInvoice ? bankName : '',
        bank_account: specialVatInvoice ? bankAccount : '',
        email,
        remark,
      }),
    onSuccess: () => {
      toast.success(t('invoices.submitted'))
      setAmount('')
      setTitle('')
      setTaxNo('')
      setCompanyAddress('')
      setCompanyPhone('')
      setBankName('')
      setBankAccount('')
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
      setCancelTargetId(null)
      invalidate()
    },
    onError: (error) => handleServerError(error),
  })

  const statusMutation = useMutation({
    mutationFn: (input: {
      id: number
      status: 'issued' | 'rejected' | 'voided'
      invoice_no?: string
      file_url?: string
      reject_reason?: string
    }) =>
      updateInvoiceStatus(input.id, {
        status: input.status,
        invoice_no: input.invoice_no,
        file_url: input.file_url,
        reject_reason: input.reject_reason,
      }),
    onSuccess: () => {
      toast.success(t('invoices.reviewSaved'))
      setReviewRow(null)
      invalidate()
    },
    onError: (error) => handleServerError(error),
  })

  const openReview = (
    row: InvoiceRequest,
    status: 'issued' | 'rejected' | 'voided'
  ) => {
    setReviewRow(row)
    setReviewStatus(status)
    setInvoiceNo('')
    setFileUrl('')
    setRejectReason('')
  }

  const submitReview = () => {
    if (!reviewRow) return
    statusMutation.mutate({
      id: reviewRow.id,
      status: reviewStatus,
      invoice_no: invoiceNo.trim(),
      file_url: fileUrl.trim(),
      reject_reason: rejectReason.trim(),
    })
  }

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
        <table className='w-full min-w-[1100px] border-collapse text-sm'>
          <thead>
            <tr className='text-muted-foreground border-border border-b text-left text-xs'>
              {showAll && (
                <th className='px-4 py-2.5 font-medium'>{t('User')}</th>
              )}
              <th className='px-4 py-2.5 font-medium'>
                {t('invoices.amount')}
              </th>
              <th className='px-4 py-2.5 font-medium'>{t('invoices.type')}</th>
              <th className='px-4 py-2.5 font-medium'>
                {t('invoices.titleCol')}
              </th>
              <th className='px-4 py-2.5 font-medium'>{t('invoices.taxNo')}</th>
              <th className='px-4 py-2.5 font-medium'>{t('invoices.email')}</th>
              <th className='px-4 py-2.5 font-medium'>
                {t('invoices.invoiceNo')}
              </th>
              <th className='px-4 py-2.5 font-medium'>{t('Status')}</th>
              <th className='px-4 py-2.5 font-medium'>
                {t('tickets.createdAt')}
              </th>
              <th className='px-4 py-2.5 font-medium'>{t('Actions')}</th>
            </tr>
          </thead>
          <tbody>
            {rows.map((row) => {
              const fileUrl = getSafeHttpUrl(row.file_url)
              return (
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
                    {formatAmount(row.amount, row.currency)}
                  </td>
                  <td className='text-muted-foreground px-4 py-2.5 text-xs'>
                    {t(`invoices.type.${row.invoice_type || 'personal'}`)}
                  </td>
                  <td className='text-foreground px-4 py-2.5'>
                    {row.title}
                    {row.remark ? (
                      <p className='text-muted-foreground mt-0.5 text-xs font-normal'>
                        {row.remark}
                      </p>
                    ) : null}
                  </td>
                  <td className='text-muted-foreground px-4 py-2.5 font-mono text-xs'>
                    {row.tax_no || '-'}
                  </td>
                  <td className='text-muted-foreground px-4 py-2.5 text-xs'>
                    {row.email || '-'}
                  </td>
                  <td className='text-muted-foreground px-4 py-2.5 text-xs'>
                    {fileUrl ? (
                      <a
                        href={fileUrl}
                        target='_blank'
                        rel='noopener noreferrer'
                        className='text-primary hover:underline'
                      >
                        {row.invoice_no || t('invoices.viewFile')}
                      </a>
                    ) : (
                      <span>
                        {row.invoice_no || (!row.reject_reason ? '-' : '')}
                      </span>
                    )}
                    {row.reject_reason ? (
                      <p className='text-destructive mt-0.5 text-xs'>
                        {row.reject_reason}
                      </p>
                    ) : null}
                  </td>
                  <td className='px-4 py-2.5'>
                    <InvoiceStatusBadge status={row.status} />
                  </td>
                  <td className='text-muted-foreground px-4 py-2.5 text-xs whitespace-nowrap'>
                    {formatTimestamp(row.created_at)}
                  </td>
                  <td className='px-4 py-2.5'>
                    <div className='flex gap-2'>
                      {showAll && canReview && row.status === 'pending' && (
                        <>
                          <Button
                            size='sm'
                            variant='outline'
                            disabled={statusMutation.isPending}
                            onClick={() => openReview(row, 'issued')}
                          >
                            {t('invoices.markIssued')}
                          </Button>
                          <Button
                            size='sm'
                            variant='ghost'
                            disabled={statusMutation.isPending}
                            onClick={() => openReview(row, 'rejected')}
                          >
                            {t('invoices.markRejected')}
                          </Button>
                        </>
                      )}
                      {showAll && canReview && row.status === 'issued' && (
                        <Button
                          size='sm'
                          variant='ghost'
                          disabled={statusMutation.isPending}
                          onClick={() => openReview(row, 'voided')}
                        >
                          {t('invoices.markVoided')}
                        </Button>
                      )}
                      {!showAll && row.status === 'pending' && (
                        <Button
                          size='sm'
                          variant='ghost'
                          disabled={cancelMutation.isPending}
                          onClick={() => setCancelTargetId(row.id)}
                        >
                          {t('Cancel')}
                        </Button>
                      )}
                      {((!showAll && row.status !== 'pending') ||
                        (showAll &&
                          (!canReview ||
                            (row.status !== 'pending' &&
                              row.status !== 'issued')))) && (
                        <span className='text-muted-foreground text-xs'>—</span>
                      )}
                    </div>
                  </td>
                </tr>
              )
            })}
          </tbody>
        </table>
      </div>
    )
  }

  let reviewDialogTitle = t('invoices.markRejected')
  if (reviewStatus === 'issued') {
    reviewDialogTitle = t('invoices.markIssued')
  } else if (reviewStatus === 'voided') {
    reviewDialogTitle = t('invoices.markVoided')
  }

  const submitDisabled =
    createMutation.isPending ||
    parsedAmount <= 0 ||
    exceedsAvailable ||
    !title.trim() ||
    !currency ||
    (companyInvoice && !taxNo.trim()) ||
    missingSpecialVatFields

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Invoice Requests')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        {canReadAll && (
          <div className='flex flex-wrap items-center gap-2'>
            <Tabs
              value={scope}
              onValueChange={(value) => {
                setScope(value as 'mine' | 'all')
                setPage(1)
              }}
            >
              <TabsList>
                <TabsTrigger value='mine'>{t('invoices.mine')}</TabsTrigger>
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
                <NativeSelectOption value='voided'>
                  {t('invoices.status.voided')}
                </NativeSelectOption>
                <NativeSelectOption value='cancelled'>
                  {t('invoices.status.cancelled')}
                </NativeSelectOption>
              </NativeSelect>
            )}
          </div>
        )}
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
        <div className='space-y-4'>
          <div className='flex flex-wrap items-center gap-2'>
            <span className='text-muted-foreground text-xs'>
              {t('invoices.currency')}
            </span>
            <NativeSelect
              value={currency}
              onChange={(event) => {
                setCurrency(event.target.value)
                setAmount('')
              }}
              aria-label={t('invoices.currency')}
              className='h-8 w-32 text-xs'
              disabled={summaries.length === 0}
            >
              {summaries.map((item) => (
                <NativeSelectOption key={item.currency} value={item.currency}>
                  {item.currency}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>

          <div className='grid gap-3 sm:grid-cols-3'>
            {[
              {
                label: t('invoices.totalPaid'),
                value: formatAmount(summary?.total_paid ?? 0, currency),
              },
              {
                label: t('invoices.usedAmount'),
                value: formatAmount(summary?.used_amount ?? 0, currency),
              },
              {
                label: t('invoices.availableAmount'),
                value: formatAmount(availableAmount, currency),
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
            {summaryQuery.isError && (
              <ErrorState
                className='mt-3'
                onRetry={() => void summaryQuery.refetch()}
              />
            )}
            {!summaryQuery.isError && summaries.length === 0 && (
              <p className='text-muted-foreground mt-3 text-xs'>
                {t('invoices.noInvoiceablePayments')}
              </p>
            )}
            {!summaryQuery.isError && summaries.length > 0 && (
              <>
                <div className='mt-3 grid gap-2 sm:grid-cols-2'>
                  <Input
                    value={amount}
                    onChange={(event) => setAmount(event.target.value)}
                    inputMode='decimal'
                    placeholder={
                      currency
                        ? t('invoices.amountWithCurrency', { currency })
                        : t('invoices.amount')
                    }
                    aria-label={
                      currency
                        ? t('invoices.amountWithCurrency', { currency })
                        : t('invoices.amount')
                    }
                    aria-invalid={exceedsAvailable || undefined}
                  />
                  <NativeSelect
                    value={invoiceType}
                    onChange={(event) =>
                      setInvoiceType(event.target.value as InvoiceType)
                    }
                    aria-label={t('invoices.type')}
                  >
                    {INVOICE_TYPES.map((type) => (
                      <NativeSelectOption key={type} value={type}>
                        {t(`invoices.type.${type}`)}
                      </NativeSelectOption>
                    ))}
                  </NativeSelect>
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
                  {specialVatInvoice && (
                    <>
                      <Input
                        value={companyAddress}
                        onChange={(event) =>
                          setCompanyAddress(event.target.value)
                        }
                        placeholder={t('invoices.companyAddress')}
                        aria-label={t('invoices.companyAddress')}
                        maxLength={256}
                      />
                      <Input
                        value={companyPhone}
                        onChange={(event) =>
                          setCompanyPhone(event.target.value)
                        }
                        placeholder={t('invoices.companyPhone')}
                        aria-label={t('invoices.companyPhone')}
                        maxLength={64}
                      />
                      <Input
                        value={bankName}
                        onChange={(event) => setBankName(event.target.value)}
                        placeholder={t('invoices.bankName')}
                        aria-label={t('invoices.bankName')}
                        maxLength={128}
                      />
                      <Input
                        value={bankAccount}
                        onChange={(event) => setBankAccount(event.target.value)}
                        placeholder={t('invoices.bankAccount')}
                        aria-label={t('invoices.bankAccount')}
                        maxLength={64}
                      />
                    </>
                  )}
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
                    {t(
                      'Requested amount exceeds available invoiceable balance'
                    )}
                  </p>
                )}
                {companyInvoice && !taxNo.trim() && (
                  <p className='text-destructive mt-2 text-xs'>
                    {t('invoices.taxNoRequired')}
                  </p>
                )}
                {missingSpecialVatFields && (
                  <p className='text-destructive mt-2 text-xs'>
                    {t('invoices.specialFieldsRequired')}
                  </p>
                )}
                <div className='mt-3 flex flex-wrap items-center gap-2'>
                  <Button
                    disabled={submitDisabled}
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
              </>
            )}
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
        <Dialog
          open={!!reviewRow}
          onOpenChange={(open) => !open && setReviewRow(null)}
          title={reviewDialogTitle}
          contentHeight='auto'
        >
          <div className='space-y-3'>
            <p className='text-muted-foreground text-xs'>
              {reviewRow
                ? `${reviewRow.title} · ${formatAmount(reviewRow.amount, reviewRow.currency)}`
                : ''}
            </p>
            {reviewRow?.invoice_type === 'company_special' && (
              <dl className='grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-2 text-sm wrap-anywhere'>
                <dt>{t('invoices.companyAddress')}</dt>
                <dd>{reviewRow.company_address || '—'}</dd>
                <dt>{t('invoices.companyPhone')}</dt>
                <dd>{reviewRow.company_phone || '—'}</dd>
                <dt>{t('invoices.bankName')}</dt>
                <dd>{reviewRow.bank_name || '—'}</dd>
                <dt>{t('invoices.bankAccount')}</dt>
                <dd>{reviewRow.bank_account || '—'}</dd>
              </dl>
            )}
            {reviewStatus === 'issued' ? (
              <>
                <Input
                  value={invoiceNo}
                  onChange={(event) => setInvoiceNo(event.target.value)}
                  placeholder={t('invoices.invoiceNo')}
                  maxLength={128}
                />
                <Input
                  value={fileUrl}
                  onChange={(event) => setFileUrl(event.target.value)}
                  placeholder={t('invoices.fileUrl')}
                  maxLength={512}
                />
                <p className='text-muted-foreground text-xs'>
                  {t('invoices.issuedDetailsHint')}
                </p>
              </>
            ) : (
              <Textarea
                value={rejectReason}
                onChange={(event) => setRejectReason(event.target.value)}
                placeholder={
                  reviewStatus === 'voided'
                    ? t('invoices.voidReason')
                    : t('invoices.rejectReason')
                }
                rows={3}
                maxLength={500}
              />
            )}
            <div className='flex justify-end gap-2'>
              <Button
                variant='ghost'
                onClick={() => setReviewRow(null)}
                disabled={statusMutation.isPending}
              >
                {t('Cancel')}
              </Button>
              <Button
                onClick={submitReview}
                disabled={
                  statusMutation.isPending ||
                  (reviewStatus === 'issued'
                    ? !invoiceNo.trim() && !fileUrl.trim()
                    : !rejectReason.trim())
                }
              >
                {t('Confirm')}
              </Button>
            </div>
          </div>
        </Dialog>

        <ConfirmDialog
          open={cancelTargetId !== null}
          onOpenChange={(open) => {
            if (!open) setCancelTargetId(null)
          }}
          title={t('invoices.cancelConfirmTitle')}
          desc={t('invoices.cancelConfirmDesc')}
          confirmText={t('Confirm')}
          destructive
          isLoading={cancelMutation.isPending}
          handleConfirm={() => {
            if (cancelTargetId !== null) {
              cancelMutation.mutate(cancelTargetId)
            }
          }}
        />
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
