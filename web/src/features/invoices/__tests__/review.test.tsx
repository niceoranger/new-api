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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { Invoices } from '..'

afterEach(() => useAuthStore.getState().auth.reset())

it('shows company and bank details only when reviewing a special VAT invoice', async () => {
  useAuthStore.getState().auth.setUser({ id: 1, username: 'admin', role: 100 })
  const details = {
    company_address: '21 Long Road',
    company_phone: '010-12345678',
    bank_name: 'City Bank',
    bank_account: '0001234567',
  }
  const invoice = {
    id: 1,
    title: 'Invoice Co',
    amount: 99,
    currency: 'CNY',
    status: 'pending',
    invoice_type: 'company_special',
    ...details,
  }
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data: url.endsWith('summary')
        ? []
        : {
            items: [
              invoice,
              { ...invoice, id: 2, invoice_type: 'company_normal' },
            ],
            total: 2,
          },
    },
  }))
  render(
    <QueryClientProvider client={new QueryClient()}>
      <Invoices />
    </QueryClientProvider>
  )
  await userEvent.click(screen.getByRole('tab', { name: 'invoices.all' }))
  const buttons = await screen.findAllByRole('button', {
    name: 'invoices.markIssued',
  })
  await userEvent.click(buttons[0])
  const review = within(await screen.findByRole('dialog'))
  for (const value of Object.values(details)) {
    expect(review.getByText(value)).toBeVisible()
  }
  await userEvent.click(review.getByRole('button', { name: 'Cancel' }))
  await userEvent.click(buttons[1])
  const normal = within(await screen.findByRole('dialog'))
  expect(normal.queryByText(details.bank_account)).toBeNull()
})
