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
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

export interface SupportTicket {
  id: number
  user_id: number
  username?: string
  title: string
  category: string
  status: string
  last_reply_at: number
  last_reply_by_admin?: boolean
  unread?: boolean
  created_at: number
  updated_at: number
}

export interface SupportTicketMessage {
  id: number
  ticket_id: number
  user_id: number
  is_admin: boolean
  content: string
  created_at: number
}

interface PagedTickets {
  items: SupportTicket[]
  total: number
}

export async function getTickets(
  page: number,
  pageSize: number,
  options: {
    all?: boolean
    status?: string
    keyword?: string
    category?: string
  } = {}
): Promise<PagedTickets> {
  const params = new URLSearchParams({
    p: String(page),
    page_size: String(pageSize),
  })
  if (options.status) params.set('status', options.status)
  if (options.keyword) params.set('keyword', options.keyword)
  if (options.category) params.set('category', options.category)
  const endpoint = options.all ? '/api/user/ticket-admin' : '/api/user/ticket'
  const res = await api.get<{
    success: boolean
    message?: string
    data?: PagedTickets
  }>(endpoint, { params })
  const body = requireServerSuccess(res.data)
  return body.data ?? { items: [], total: 0 }
}

export async function getTicketDetail(ticketId: number, beforeId?: number) {
  const res = await api.get<{
    success: boolean
    message?: string
    data?: {
      ticket: SupportTicket
      messages: SupportTicketMessage[]
      has_more: boolean
    }
  }>(`/api/user/ticket/${ticketId}`, {
    params: beforeId ? { before_id: beforeId } : undefined,
  })
  const body = requireServerSuccess(res.data)
  return body.data
}

export async function createTicket(input: {
  title: string
  category: string
  content: string
}) {
  const res = await api.post<{
    success: boolean
    message?: string
    data?: SupportTicket
  }>('/api/user/ticket', input)
  return requireServerSuccess(res.data)
}

export async function replyTicket(ticketId: number, content: string) {
  const res = await api.post<{ success: boolean; message?: string }>(
    `/api/user/ticket/${ticketId}/reply`,
    { content }
  )
  return requireServerSuccess(res.data)
}

export async function closeTicket(ticketId: number) {
  const res = await api.put<{ success: boolean; message?: string }>(
    `/api/user/ticket/${ticketId}/close`
  )
  return requireServerSuccess(res.data)
}

export async function adminReplyTicket(ticketId: number, content: string) {
  const res = await api.post<{ success: boolean; message?: string }>(
    `/api/user/ticket-admin/${ticketId}/reply`,
    { content }
  )
  return requireServerSuccess(res.data)
}

export async function updateTicketStatus(ticketId: number, status: string) {
  const res = await api.put<{ success: boolean; message?: string }>(
    `/api/user/ticket-admin/${ticketId}/status`,
    { status }
  )
  return requireServerSuccess(res.data)
}
