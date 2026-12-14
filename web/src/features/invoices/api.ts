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

export interface InvoiceRequest {
  id: number
  user_id: number
  username?: string
  amount: number
  currency: string
  invoice_type: string
  title: string
  tax_no: string
  company_address?: string
  company_phone?: string
  bank_name?: string
  bank_account?: string
  email: string
  remark: string
  status: string
  invoice_no: string
  file_url: string
  reject_reason: string
  reviewed_by: number
  reviewed_at: number
  created_at: number
  updated_at: number
}

export interface InvoiceSummary {
  currency: string
  total_paid: number
  used_amount: number
  available_amount: number
}

interface PagedInvoices {
  items: InvoiceRequest[]
  total: number
}

export async function getInvoiceSummary(): Promise<InvoiceSummary[]> {
  const res = await api.get<{
    success: boolean
    message?: string
    data?: InvoiceSummary[]
  }>('/api/user/invoice/summary')
  const body = requireServerSuccess(res.data)
  return body.data ?? []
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
  const res = await api.get<{
    success: boolean
    message?: string
    data?: PagedInvoices
  }>(options.all ? '/api/user/invoice-admin' : '/api/user/invoice', { params })
  const body = requireServerSuccess(res.data)
  return body.data ?? { items: [], total: 0 }
}

export async function createInvoice(input: {
  amount: number
  currency: string
  invoice_type: string
  title: string
  tax_no: string
  company_address?: string
  company_phone?: string
  bank_name?: string
  bank_account?: string
  email: string
  remark: string
}) {
  const res = await api.post<{
    success: boolean
    message?: string
    data?: InvoiceRequest
  }>('/api/user/invoice', input)
  return requireServerSuccess(res.data)
}

export async function cancelInvoice(id: number) {
  const res = await api.delete<{ success: boolean; message?: string }>(
    `/api/user/invoice/${id}`
  )
  return requireServerSuccess(res.data)
}

export async function updateInvoiceStatus(
  id: number,
  input: {
    status: string
    invoice_no?: string
    file_url?: string
    reject_reason?: string
  }
) {
  const res = await api.put<{ success: boolean; message?: string }>(
    `/api/user/invoice-admin/${id}/status`,
    input
  )
  return requireServerSuccess(res.data)
}
