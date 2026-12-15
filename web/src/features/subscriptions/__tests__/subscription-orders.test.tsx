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
import { expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { SubscriptionOrdersDialog } from '../components/dialogs/subscription-orders-dialog'

const order = {
  trade_no: 'SUBUSR001',
  user_id: 7,
  plan_id: 9,
  money: 99,
  currency: 'CNY',
  payment_method: 'alipay_direct',
  create_time: 1740000000,
  status: 'pending',
}
const orders = (items: (typeof order)[], total = items.length) => ({
  data: { success: true, data: { items, total } },
})

async function openOrders() {
  render(
    <QueryClientProvider
      client={
        new QueryClient({ defaultOptions: { queries: { retry: false } } })
      }
    >
      <SubscriptionOrdersDialog />
    </QueryClientProvider>
  )
  await userEvent.click(
    screen.getByRole('button', { name: 'Subscription Orders' })
  )
  return within(await screen.findByRole('dialog'))
}

it('loads orders only on demand, paginates, then resets to the first page when filtering', async () => {
  const get = vi
    .spyOn(api, 'get')
    .mockResolvedValueOnce(orders([order], 11))
    .mockResolvedValueOnce(
      orders([{ ...order, trade_no: 'SUBUSR002', status: 'success' }], 11)
    )
    .mockResolvedValue(orders([]))
  const dialog = await openOrders()
  expect(await dialog.findByText(order.trade_no)).toBeVisible()
  expect(dialog.getByText(/¥99\.00/)).toBeVisible()
  await userEvent.click(dialog.getByRole('button', { name: 'Go to next page' }))
  await dialog.findByText('SUBUSR002')
  expect(get).toHaveBeenLastCalledWith('/api/subscription/admin/orders', {
    params: { p: 2, page_size: 10, status: '' },
  })
  expect(dialog.queryByRole('button', { name: 'Complete Order' })).toBeNull()
  await userEvent.selectOptions(
    dialog.getByRole('combobox', { name: 'Status' }),
    'paid_pending_review'
  )
  expect(await dialog.findByText('orders.empty')).toBeVisible()
  expect(get).toHaveBeenLastCalledWith('/api/subscription/admin/orders', {
    params: { p: 1, page_size: 10, status: 'paid_pending_review' },
  })
})

it('requires a separate override confirmation when a manual completion hits the purchase limit', async () => {
  vi.spyOn(api, 'get')
    .mockResolvedValueOnce(orders([{ ...order, status: 'expired' }]))
    .mockResolvedValueOnce(
      orders([{ ...order, status: 'paid_pending_review' }])
    )
    .mockResolvedValue(orders([{ ...order, status: 'success' }]))
  const post = vi
    .spyOn(api, 'post')
    .mockResolvedValueOnce({
      data: {
        success: false,
        message: 'Purchase limit for this plan has been reached',
      },
    })
    .mockResolvedValue({
      data: { success: true, data: { ...order, status: 'success' } },
    })
  const dialog = await openOrders()
  await userEvent.click(
    await dialog.findByRole('button', { name: 'Complete Order' })
  )
  const confirm = within(await screen.findByRole('alertdialog'))
  expect(confirm.getByText(/Verify that payment/)).toBeVisible()
  expect(post).not.toHaveBeenCalled()
  await userEvent.click(confirm.getByRole('button', { name: 'Confirm' }))
  await dialog.findByRole('cell', { name: 'Payment received, awaiting review' })
  expect(post).toHaveBeenCalledWith(
    '/api/subscription/admin/orders/SUBUSR001/complete'
  )
  await userEvent.click(dialog.getByRole('button', { name: 'Complete Order' }))
  const review = within(await screen.findByRole('alertdialog'))
  expect(review.getByText(/override the purchase limit/)).toBeVisible()
  expect(post).toHaveBeenCalledTimes(1)
  await userEvent.click(review.getByRole('button', { name: 'Confirm' }))
  await dialog.findByRole('cell', { name: 'Success' })
  expect(post).toHaveBeenCalledTimes(2)
  expect(post).toHaveBeenLastCalledWith(
    '/api/subscription/admin/orders/SUBUSR001/complete?approve_review=true'
  )
  expect(dialog.queryByRole('button', { name: 'Complete Order' })).toBeNull()
})

it('offers a retry instead of an empty order table on business failure', async () => {
  vi.spyOn(api, 'get')
    .mockResolvedValueOnce({ data: { success: false, message: 'Unavailable' } })
    .mockResolvedValue(orders([]))
  const dialog = await openOrders()
  await userEvent.click(await dialog.findByRole('button', { name: 'Retry' }))
  expect(await dialog.findByText('orders.empty')).toBeVisible()
})
