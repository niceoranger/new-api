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

export interface InvoiceRequest {
  id: number
  user_id: number
  amount: number
  title: string
  tax_no: string
  email: string
  remark: string
  status: string
  created_at: number
  updated_at: number
}

interface PagedInvoices {
  items: InvoiceRequest[]
  total: number
}

export async function getInvoices(
  page: number,
  pageSize: number,
  options: { all?: boolean; status?: string } = {}
): Promise<PagedInvoices> {
  const params = new URLSearchParams({
    p: String(page),
    page_size: String(pageSize),
  })
  if (options.status) params.set('status', options.status)
  const res = await api.get<{ success: boolean; data?: PagedInvoices }>(
    options.all ? '/api/user/invoice-admin' : '/api/user/invoice',
    { params }
  )
  return res.data?.data ?? { items: [], total: 0 }
}

export async function createInvoice(input: {
  amount: number
  title: string
  tax_no: string
  email: string
  remark: string
}) {
  const res = await api.post('/api/user/invoice', input)
  return res.data
}

export async function updateInvoiceStatus(id: number, status: string) {
  const res = await api.put(`/api/user/invoice-admin/${id}/status`, { status })
  return res.data
}
