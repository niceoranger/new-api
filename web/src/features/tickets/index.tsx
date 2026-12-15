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
import {
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query'
import { MessageSquarePlus, Send } from 'lucide-react'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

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
import { useDebounce } from '@/hooks/use-debounce'
import { hasPermission } from '@/lib/admin-permissions'
import { formatTimestamp } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import {
  adminReplyTicket,
  closeTicket,
  createTicket,
  getTicketDetail,
  getTickets,
  replyTicket,
  updateTicketStatus,
  type SupportTicket,
} from './api'

const PAGE_SIZE = 20

const TICKET_CATEGORIES = [
  { value: 'general', labelKey: 'tickets.category.general' },
  { value: 'billing', labelKey: 'tickets.category.billing' },
  { value: 'technical', labelKey: 'tickets.category.technical' },
  { value: 'account', labelKey: 'tickets.category.account' },
] as const

function ticketStatusKey(status: string): string {
  if (status === 'open') return 'tickets.status.open'
  if (status === 'processing') return 'tickets.status.processing'
  return 'tickets.status.closed'
}

function TicketStatusBadge(props: { status: string }) {
  const { t } = useTranslation()
  if (props.status === 'open') {
    return <Badge variant='warning'>{t('tickets.status.open')}</Badge>
  }
  if (props.status === 'processing') {
    return <Badge>{t('tickets.status.processing')}</Badge>
  }
  return <Badge variant='secondary'>{t('tickets.status.closed')}</Badge>
}

export function Tickets() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const user = useAuthStore((state) => state.auth.user)
  const canReadAllTickets = hasPermission(user, 'support_ticket', 'read')
  const canManageTickets = hasPermission(user, 'support_ticket', 'write')
  const [scope, setScope] = useState<'mine' | 'all'>('mine')
  const [statusFilter, setStatusFilter] = useState('')
  const [categoryFilter, setCategoryFilter] = useState('')
  const [keyword, setKeyword] = useState('')
  const debouncedKeyword = useDebounce(keyword)
  const [page, setPage] = useState(1)
  const [openTicketId, setOpenTicketId] = useState<number | null>(null)
  const [createOpen, setCreateOpen] = useState(false)
  const [title, setTitle] = useState('')
  const [category, setCategory] = useState('general')
  const [content, setContent] = useState('')
  const [reply, setReply] = useState('')

  const showAll = scope === 'all' && canReadAllTickets
  const listQuery = useQuery({
    queryKey: [
      'tickets',
      scope,
      statusFilter,
      categoryFilter,
      debouncedKeyword,
      page,
    ],
    queryFn: () =>
      getTickets(page, PAGE_SIZE, {
        all: showAll,
        status: statusFilter || undefined,
        category: categoryFilter || undefined,
        keyword: debouncedKeyword || undefined,
      }),
  })
  const detailQuery = useInfiniteQuery({
    queryKey: ['tickets', 'detail', openTicketId],
    initialPageParam: 0,
    queryFn: ({ pageParam }) =>
      getTicketDetail(openTicketId as number, pageParam),
    getNextPageParam: (page) =>
      page?.has_more ? page.messages[0]?.id : undefined,
    enabled: openTicketId !== null,
  })
  const detail = detailQuery.data?.pages[0]
  const threadRef = useRef<HTMLDivElement>(null)
  const newestMessageId = detail?.messages.at(-1)?.id
  useEffect(() => {
    const thread = threadRef.current
    if (thread && newestMessageId) thread.scrollTop = thread.scrollHeight
  }, [openTicketId, newestMessageId])
  useEffect(() => {
    if (!detail) return
    // Opening the detail marks the ticket read on the server, so refresh the
    // list (but not the detail query itself) to clear its unread marker.
    void queryClient.invalidateQueries({
      queryKey: ['tickets'],
      predicate: (query) => query.queryKey[1] !== 'detail',
    })
  }, [detail, queryClient])

  const rows = listQuery.data?.items ?? []
  const total = listQuery.data?.total ?? 0
  const pageCount = Math.max(1, Math.ceil(total / PAGE_SIZE))
  const isClosed = detail?.ticket.status === 'closed'
  const isOwner = detail?.ticket.user_id === user?.id

  const invalidate = () => {
    void queryClient.invalidateQueries({ queryKey: ['tickets'] })
  }

  const createMutation = useMutation({
    mutationFn: () => createTicket({ title, category, content }),
    onSuccess: () => {
      toast.success(t('tickets.created'))
      setCreateOpen(false)
      setTitle('')
      setCategory('general')
      setContent('')
      invalidate()
    },
    onError: (error) => handleServerError(error),
  })

  const sendReply = () => {
    if (openTicketId === null) return Promise.resolve()
    if (canManageTickets && !isOwner) {
      return adminReplyTicket(openTicketId, reply).then(() => undefined)
    }
    return replyTicket(openTicketId, reply).then(() => undefined)
  }

  const replyMutation = useMutation({
    mutationFn: sendReply,
    onSuccess: () => {
      setReply('')
      invalidate()
    },
    onError: (error) => handleServerError(error),
  })

  const statusMutation = useMutation({
    mutationFn: (status: string) => {
      if (openTicketId === null) return Promise.resolve()
      if (!canManageTickets && status === 'closed') {
        return closeTicket(openTicketId).then(() => undefined)
      }
      return updateTicketStatus(openTicketId, status).then(() => undefined)
    },
    onSuccess: () => invalidate(),
    onError: (error) => handleServerError(error),
  })

  const handleOpenTicket = (ticketId: number) => {
    setReply('')
    setOpenTicketId(ticketId)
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
        {t('tickets.empty')}
      </p>
    )
  } else {
    listBody = (
      <div className='overflow-x-auto'>
        <table className='w-full min-w-[640px] border-collapse text-sm'>
          <thead>
            <tr className='text-muted-foreground border-border border-b text-left text-xs'>
              <th className='px-4 py-2.5 font-medium'>
                {t('tickets.titleCol')}
              </th>
              {showAll && (
                <th className='px-4 py-2.5 font-medium'>{t('User')}</th>
              )}
              <th className='px-4 py-2.5 font-medium'>{t('Status')}</th>
              <th className='px-4 py-2.5 font-medium'>
                {t('tickets.category')}
              </th>
              <th className='px-4 py-2.5 font-medium'>
                {t('tickets.lastReply')}
              </th>
              <th className='px-4 py-2.5 font-medium'>
                {t('tickets.createdAt')}
              </th>
            </tr>
          </thead>
          <tbody>
            {rows.map((row: SupportTicket) => (
              <tr
                key={row.id}
                className='border-border/60 hover:bg-muted/30 cursor-pointer border-b last:border-0'
                onClick={() => handleOpenTicket(row.id)}
              >
                <td className='text-foreground px-4 py-2.5 font-medium'>
                  <span className='flex items-center gap-2'>
                    {row.unread && (
                      <span
                        className='bg-primary size-2 shrink-0 rounded-full'
                        aria-label={t('tickets.unread')}
                      />
                    )}
                    {row.title}
                  </span>
                </td>
                {showAll && (
                  <td className='text-muted-foreground px-4 py-2.5 text-xs'>
                    {row.username || `#${row.user_id}`}
                  </td>
                )}
                <td className='px-4 py-2.5'>
                  <TicketStatusBadge status={row.status} />
                </td>
                <td className='text-muted-foreground px-4 py-2.5 text-xs'>
                  {(() => {
                    const labelKey = TICKET_CATEGORIES.find(
                      (item) => item.value === row.category
                    )?.labelKey
                    return labelKey ? t(labelKey) : row.category
                  })()}
                </td>
                <td className='text-muted-foreground px-4 py-2.5 text-xs'>
                  {row.last_reply_at ? formatTimestamp(row.last_reply_at) : '-'}
                </td>
                <td className='text-muted-foreground px-4 py-2.5 text-xs'>
                  {row.created_at ? formatTimestamp(row.created_at) : '-'}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    )
  }

  let threadContent: ReactNode
  if (detailQuery.isLoading) {
    threadContent = <Skeleton className='h-24 w-full' />
  } else if (detailQuery.isError && !detail) {
    threadContent = <ErrorState onRetry={() => void detailQuery.refetch()} />
  } else {
    const messages = [...(detailQuery.data?.pages ?? [])]
      .reverse()
      .flatMap((page) => page?.messages ?? [])
    threadContent = messages.map((message) => {
      let authorLabel: string
      if (message.is_admin) {
        authorLabel = t('tickets.operator')
      } else if (message.user_id === user?.id) {
        authorLabel = t('tickets.you')
      } else {
        authorLabel = detail?.ticket.username || `#${message.user_id}`
      }
      return (
        <div
          key={message.id}
          className={
            message.is_admin
              ? 'bg-primary/10 border-primary/25 rounded-lg border p-3'
              : 'bg-muted/40 border-border rounded-lg border p-3'
          }
        >
          <p className='text-muted-foreground mb-1 text-[11px]'>
            {authorLabel}
            {' · '}
            {formatTimestamp(message.created_at)}
          </p>
          <p className='text-foreground text-sm whitespace-pre-line'>
            {message.content}
          </p>
        </div>
      )
    })
  }

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Support Tickets')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <div className='flex flex-wrap items-center gap-2'>
          <Input
            value={keyword}
            onChange={(event) => {
              setKeyword(event.target.value)
              setPage(1)
            }}
            placeholder={t('tickets.searchPlaceholder')}
            aria-label={t('tickets.searchPlaceholder')}
            className='h-8 w-44 text-xs'
          />
          <NativeSelect
            value={categoryFilter}
            onChange={(event) => {
              setCategoryFilter(event.target.value)
              setPage(1)
            }}
            aria-label={t('tickets.category')}
            className='h-8 w-32 text-xs'
          >
            <NativeSelectOption value=''>
              {t('tickets.category.all')}
            </NativeSelectOption>
            {TICKET_CATEGORIES.map((item) => (
              <NativeSelectOption key={item.value} value={item.value}>
                {t(item.labelKey)}
              </NativeSelectOption>
            ))}
          </NativeSelect>
          {canReadAllTickets && (
            <>
              <Tabs
                value={scope}
                onValueChange={(value) => {
                  setScope(value as 'mine' | 'all')
                  setPage(1)
                }}
              >
                <TabsList>
                  <TabsTrigger value='mine'>{t('tickets.mine')}</TabsTrigger>
                  <TabsTrigger value='all'>{t('tickets.all')}</TabsTrigger>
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
                  <NativeSelectOption value='open'>
                    {t('tickets.status.open')}
                  </NativeSelectOption>
                  <NativeSelectOption value='processing'>
                    {t('tickets.status.processing')}
                  </NativeSelectOption>
                  <NativeSelectOption value='closed'>
                    {t('tickets.status.closed')}
                  </NativeSelectOption>
                </NativeSelect>
              )}
            </>
          )}
          <Button size='sm' onClick={() => setCreateOpen(true)}>
            <MessageSquarePlus className='size-4' aria-hidden='true' />
            {t('tickets.new')}
          </Button>
        </div>
      </SectionPageLayout.Actions>
      <SectionPageLayout.Content>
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
        <Dialog
          open={createOpen}
          onOpenChange={setCreateOpen}
          title={t('tickets.new')}
          contentHeight='auto'
          footer={
            <>
              <Button variant='outline' onClick={() => setCreateOpen(false)}>
                {t('Cancel')}
              </Button>
              <Button
                disabled={
                  createMutation.isPending || !title.trim() || !content.trim()
                }
                onClick={() => createMutation.mutate()}
              >
                {t('Submit')}
              </Button>
            </>
          }
        >
          <div className='space-y-3'>
            <div className='grid gap-3 sm:grid-cols-[minmax(0,1fr)_10rem]'>
              <Input
                value={title}
                onChange={(event) => setTitle(event.target.value)}
                placeholder={t('tickets.titlePlaceholder')}
                aria-label={t('tickets.titleCol')}
                maxLength={200}
              />
              <NativeSelect
                value={category}
                onChange={(event) => setCategory(event.target.value)}
                aria-label={t('tickets.category')}
              >
                {TICKET_CATEGORIES.map((item) => (
                  <NativeSelectOption key={item.value} value={item.value}>
                    {t(item.labelKey)}
                  </NativeSelectOption>
                ))}
              </NativeSelect>
            </div>
            <Textarea
              value={content}
              onChange={(event) => setContent(event.target.value)}
              placeholder={t('tickets.contentPlaceholder')}
              aria-label={t('tickets.contentPlaceholder')}
              rows={6}
              maxLength={10000}
            />
          </div>
        </Dialog>

        <Dialog
          open={openTicketId !== null}
          onOpenChange={(open) => {
            if (!open) {
              setOpenTicketId(null)
              setReply('')
            }
          }}
          title={detail?.ticket.title ?? t('tickets.detailTitle')}
          description={
            detail
              ? `${t(ticketStatusKey(detail.ticket.status))} · #${detail.ticket.id}${detail.ticket.username && !isOwner ? ` · ${detail.ticket.username}` : ''}`
              : undefined
          }
          contentHeight='auto'
          contentClassName='sm:max-w-2xl'
          footer={
            <div className='flex w-full items-center justify-between gap-2'>
              <div className='flex gap-2'>
                {(canManageTickets || isOwner) && detail && !isClosed && (
                  <Button
                    variant='outline'
                    size='sm'
                    disabled={statusMutation.isPending}
                    onClick={() => statusMutation.mutate('closed')}
                  >
                    {t('tickets.close')}
                  </Button>
                )}
                {canManageTickets && detail && isClosed && (
                  <Button
                    variant='outline'
                    size='sm'
                    disabled={statusMutation.isPending}
                    onClick={() => statusMutation.mutate('processing')}
                  >
                    {t('tickets.reopen')}
                  </Button>
                )}
              </div>
              <Button
                disabled={isClosed || replyMutation.isPending || !reply.trim()}
                onClick={() => replyMutation.mutate()}
              >
                <Send className='size-4' aria-hidden='true' />
                {t('tickets.send')}
              </Button>
            </div>
          }
        >
          <div className='space-y-3'>
            <div
              ref={threadRef}
              className='max-h-72 space-y-3 overflow-y-auto pr-1'
            >
              {detailQuery.hasNextPage && (
                <Button
                  variant='outline'
                  size='sm'
                  className='w-full'
                  disabled={detailQuery.isFetching}
                  onClick={() => void detailQuery.fetchNextPage()}
                >
                  {detailQuery.isFetchingNextPage
                    ? t('Loading...')
                    : t('Load older messages')}
                </Button>
              )}
              {threadContent}
            </div>
            {isClosed ? (
              <p className='text-muted-foreground bg-muted/40 rounded-lg px-3 py-2 text-xs'>
                {t('Ticket is closed')}
              </p>
            ) : (
              <Textarea
                value={reply}
                onChange={(event) => setReply(event.target.value)}
                placeholder={t('tickets.replyPlaceholder')}
                aria-label={t('tickets.replyPlaceholder')}
                rows={3}
                maxLength={10000}
              />
            )}
          </div>
        </Dialog>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
