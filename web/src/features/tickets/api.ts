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

export interface SupportTicket {
  id: number
  user_id: number
  title: string
  category: string
  status: string
  last_reply_at: number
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
  options: { all?: boolean; status?: string } = {}
): Promise<PagedTickets> {
  const params = new URLSearchParams({
    p: String(page),
    page_size: String(pageSize),
  })
  if (options.status) params.set('status', options.status)
  const endpoint = options.all ? '/api/user/ticket-admin' : '/api/user/ticket'
  const res = await api.get<{ success: boolean; data?: PagedTickets }>(
    endpoint,
    { params }
  )
  return res.data?.data ?? { items: [], total: 0 }
}

export async function getTicketDetail(ticketId: number) {
  const res = await api.get<{
    success: boolean
    data?: { ticket: SupportTicket; messages: SupportTicketMessage[] }
  }>(`/api/user/ticket/${ticketId}`)
  return res.data?.data
}

export async function createTicket(input: {
  title: string
  category: string
  content: string
}) {
  const res = await api.post('/api/user/ticket', input)
  return res.data
}

export async function replyTicket(ticketId: number, content: string) {
  const res = await api.post(`/api/user/ticket/${ticketId}/reply`, { content })
  return res.data
}

export async function adminReplyTicket(ticketId: number, content: string) {
  const res = await api.post(`/api/user/ticket-admin/${ticketId}/reply`, {
    content,
  })
  return res.data
}

export async function updateTicketStatus(ticketId: number, status: string) {
  const res = await api.put(`/api/user/ticket-admin/${ticketId}/status`, {
    status,
  })
  return res.data
}
