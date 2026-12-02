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
import { MessageSquarePlus, Send } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { SectionPageLayout } from '@/components/layout'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { Textarea } from '@/components/ui/textarea'
import { formatTimestamp } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import {
  adminReplyTicket,
  createTicket,
  getTicketDetail,
  getTickets,
  replyTicket,
  updateTicketStatus,
  type SupportTicket,
} from './api'

const PAGE_SIZE = 20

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
  const isAdmin = (user?.role ?? 0) >= ROLE.ADMIN
  const [scope, setScope] = useState<'mine' | 'all'>('mine')
  const [page, setPage] = useState(1)
  const [openTicketId, setOpenTicketId] = useState<number | null>(null)
  const [createOpen, setCreateOpen] = useState(false)
  const [title, setTitle] = useState('')
  const [content, setContent] = useState('')
  const [reply, setReply] = useState('')

  const listQuery = useQuery({
    queryKey: ['tickets', scope, page],
    queryFn: () =>
      getTickets(page, PAGE_SIZE, { all: scope === 'all' && isAdmin }),
  })
  const detailQuery = useQuery({
    queryKey: ['tickets', 'detail', openTicketId],
    queryFn: () => getTicketDetail(openTicketId as number),
    enabled: openTicketId !== null,
  })

  const rows = listQuery.data?.items ?? []
  const total = listQuery.data?.total ?? 0
  const pageCount = Math.max(1, Math.ceil(total / PAGE_SIZE))
  const detail = detailQuery.data

  const invalidate = () => {
    queryClient.invalidateQueries({ queryKey: ['tickets'] })
  }

  const createMutation = useMutation({
    mutationFn: () => createTicket({ title, category: 'general', content }),
    onSuccess: () => {
      toast.success(t('tickets.created'))
      setCreateOpen(false)
      setTitle('')
      setContent('')
      invalidate()
    },
    onError: (error) => handleServerError(error),
  })

  const sendReply = () => {
    if (openTicketId === null) return Promise.resolve()
    if (isAdmin && detail?.ticket.user_id !== user?.id) {
      return adminReplyTicket(openTicketId, reply)
    }
    return replyTicket(openTicketId, reply)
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
    mutationFn: (status: string) =>
      openTicketId === null
        ? Promise.resolve()
        : updateTicketStatus(openTicketId, status),
    onSuccess: () => invalidate(),
    onError: (error) => handleServerError(error),
  })

  let listBody
  if (listQuery.isLoading) {
    listBody = (
      <div className='space-y-2 p-4'>
        <Skeleton className='h-8 w-full' />
        <Skeleton className='h-8 w-full' />
      </div>
    )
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
              <th className='px-4 py-2.5 font-medium'>{t('Status')}</th>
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
                onClick={() => setOpenTicketId(row.id)}
              >
                <td className='text-foreground px-4 py-2.5 font-medium'>
                  {row.title}
                </td>
                <td className='px-4 py-2.5'>
                  <TicketStatusBadge status={row.status} />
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

  return (
    <SectionPageLayout fixedContent>
      <SectionPageLayout.Title>{t('Support Tickets')}</SectionPageLayout.Title>
      <SectionPageLayout.Actions>
        <div className='flex items-center gap-2'>
          {isAdmin && (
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
      </SectionPageLayout.Content>

      <Dialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        title={t('tickets.new')}
        description={
          detail
            ? `${t(ticketStatusKey(detail.ticket.status))} · #${detail.ticket.id}`
            : undefined
        }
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
          <Input
            value={title}
            onChange={(event) => setTitle(event.target.value)}
            placeholder={t('tickets.titlePlaceholder')}
            aria-label={t('tickets.titleCol')}
          />
          <Textarea
            value={content}
            onChange={(event) => setContent(event.target.value)}
            placeholder={t('tickets.contentPlaceholder')}
            aria-label={t('tickets.contentPlaceholder')}
            rows={6}
          />
        </div>
      </Dialog>

      <Dialog
        open={openTicketId !== null}
        onOpenChange={(open) => {
          if (!open) setOpenTicketId(null)
        }}
        title={detail?.ticket.title ?? t('tickets.detailTitle')}
        description={
          detail
            ? `${t(ticketStatusKey(detail.ticket.status))} · #${detail.ticket.id}`
            : undefined
        }
        contentHeight='auto'
        contentClassName='sm:max-w-2xl'
        footer={
          <div className='flex w-full items-center justify-between gap-2'>
            <div className='flex gap-2'>
              {isAdmin && detail && detail.ticket.status !== 'closed' && (
                <Button
                  variant='outline'
                  size='sm'
                  onClick={() => statusMutation.mutate('closed')}
                >
                  {t('tickets.close')}
                </Button>
              )}
              {isAdmin && detail && detail.ticket.status === 'closed' && (
                <Button
                  variant='outline'
                  size='sm'
                  onClick={() => statusMutation.mutate('processing')}
                >
                  {t('tickets.reopen')}
                </Button>
              )}
            </div>
            <Button
              disabled={replyMutation.isPending || !reply.trim()}
              onClick={() => replyMutation.mutate()}
            >
              <Send className='size-4' aria-hidden='true' />
              {t('tickets.send')}
            </Button>
          </div>
        }
      >
        <div className='space-y-3'>
          <div className='max-h-72 space-y-3 overflow-y-auto pr-1'>
            {detailQuery.isLoading ? (
              <Skeleton className='h-24 w-full' />
            ) : (
              detail?.messages.map((message) => (
                <div
                  key={message.id}
                  className={
                    message.is_admin
                      ? 'bg-primary/10 border-primary/25 rounded-lg border p-3'
                      : 'bg-muted/40 border-border rounded-lg border p-3'
                  }
                >
                  <p className='text-muted-foreground mb-1 text-[11px]'>
                    {message.is_admin
                      ? t('tickets.operator')
                      : t('tickets.you')}
                    {' · '}
                    {formatTimestamp(message.created_at)}
                  </p>
                  <p className='text-foreground text-sm whitespace-pre-line'>
                    {message.content}
                  </p>
                </div>
              ))
            )}
          </div>
          <Textarea
            value={reply}
            onChange={(event) => setReply(event.target.value)}
            placeholder={t('tickets.replyPlaceholder')}
            aria-label={t('tickets.replyPlaceholder')}
            rows={3}
          />
        </div>
      </Dialog>
    </SectionPageLayout>
  )
}
