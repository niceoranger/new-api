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
*/
import { QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, test, vi } from 'vitest'

import { Wallet } from '@/features/wallet'
import { api } from '@/lib/api'
import { createAppQueryClient } from '@/lib/query-client'

function renderWallet() {
  render(
    <QueryClientProvider client={createAppQueryClient()}>
      <Wallet />
    </QueryClientProvider>
  )
}

// What each gateway quotes for a whole-unit top-up amount
const unitQuotes: Record<number, string> = {
  1: '7.15',
  10: '71.50',
  100: '715.00',
}

const unitTopupInfo = {
  enable_online_topup: false,
  enable_direct_pay_topup: true,
  direct_pay_min_topup: 1,
  enable_stripe_topup: false,
  pay_methods: [
    { name: '支付宝', type: 'alipay_direct', min_topup: '1' },
    { name: '微信支付', type: 'wxpay_direct', min_topup: '1' },
  ],
  min_topup: 1,
  stripe_min_topup: 1,
  amount_options: [10, 100],
  discount: {},
  enable_redemption: true,
}

const getResponses: Record<string, unknown> = {
  '/api/user/topup/info': unitTopupInfo,
  '/api/user/self': {
    id: 1,
    username: 'ayou',
    quota: 0,
    used_quota: 0,
    request_count: 0,
    aff_quota: 0,
    aff_history_quota: 0,
    aff_count: 0,
    group: 'default',
  },
  '/api/subscription/self': {
    billing_preference: 'subscription_first',
    subscriptions: [],
    all_subscriptions: [],
  },
}

function mockGateway(
  options: {
    // A console that shows money in CNY, where the CNY gateways are priced in CNY
    cny?: boolean
    // Quotes by the amount a request names: whole units, or CNY on a CNY console
    quotes?: Record<number, string>
  } = {}
) {
  const quotes = options.quotes ?? unitQuotes
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: {
      success: true,
      data:
        options.cny && url === '/api/user/topup/info'
          ? { ...unitTopupInfo, amount_unit: 'CNY', discount: { 100: 0.9 } }
          : (getResponses[url] ?? []),
    },
  }))

  return vi.spyOn(api, 'post').mockImplementation(async (url, body) => {
    const request = body as {
      amount?: number
      cny_amount?: number
      payment_method?: string
    }
    const requested = request.cny_amount ?? request.amount ?? 0
    if (url === '/api/user/direct-pay/amount') {
      return {
        data: { success: true, data: quotes[requested] ?? '' },
      }
    }
    if (url === '/api/user/direct-pay/pay') {
      return {
        data: {
          success: true,
          data: {
            trade_no: 'USR1NOorder1',
            qr_code: 'https://qr.alipay.com/order1',
            amount: requested,
            money: Number.parseFloat(quotes[requested] ?? '0'),
            payment_method: request.payment_method,
            status: 'pending',
          },
        },
      }
    }
    return { data: { success: false } }
  })
}

test('selecting an amount and a payment method places the order only after the confirm button and dialog', async () => {
  const post = mockGateway()
  const user = userEvent.setup()
  renderWallet()

  // The first gateway is the one selected as soon as the top-up options load
  expect(await screen.findByRole('button', { name: '支付宝' })).toHaveAttribute(
    'aria-pressed',
    'true'
  )
  const confirm = screen.getByRole('button', { name: /^Confirm payment / })
  await waitFor(() => expect(confirm).toBeEnabled())
  expect(confirm).toHaveTextContent(/^Confirm payment .*7\.15$/)

  await user.click(screen.getByRole('button', { name: '100' }))
  await waitFor(() =>
    expect(confirm).toHaveTextContent(/^Confirm payment .*715\.00$/)
  )

  // Switching the gateway only changes the method to pay with
  await user.click(screen.getByRole('button', { name: '微信支付' }))
  expect(screen.getByRole('button', { name: '微信支付' })).toHaveAttribute(
    'aria-pressed',
    'true'
  )
  await waitFor(() => expect(confirm).toBeEnabled())
  expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  expect(post).not.toHaveBeenCalledWith(
    '/api/user/direct-pay/pay',
    expect.anything(),
    expect.anything()
  )

  await user.click(confirm)
  expect(await screen.findByRole('alertdialog')).toHaveTextContent(/715\.00/)

  await user.click(screen.getByRole('button', { name: 'Confirm Payment' }))
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/user/direct-pay/pay',
      { amount: 100, payment_method: 'wxpay_direct', is_mobile: false },
      expect.anything()
    )
  )
})

test('an amount below the minimum of every gateway keeps the confirm button disabled', async () => {
  mockGateway()
  renderWallet()

  const amount = await screen.findByRole('spinbutton', {
    name: 'Custom Amount',
  })
  await userEvent.clear(amount)
  await userEvent.type(amount, '0')

  const confirm = screen.getByRole('button', { name: /^Confirm payment / })
  await waitFor(() => expect(confirm).toBeDisabled())
  expect(confirm).toHaveTextContent(/^Confirm payment .*0\.00$/)
})

test('the wallet page keeps its redemption field and shows no referral card once the top-up options load', async () => {
  mockGateway()
  renderWallet()

  // Referrals have their own page, so the wallet stops at the top-up form and
  // the redemption field
  expect(await screen.findByRole('button', { name: '支付宝' })).toBeVisible()

  expect(screen.getByRole('textbox', { name: 'Have a Code?' })).toBeVisible()
  expect(
    screen.queryByRole('heading', { name: 'Referral Program' })
  ).not.toBeInTheDocument()
})

test('a console that shows money in CNY quotes and pays the amount in CNY', async () => {
  const post = mockGateway({
    cny: true,
    quotes: { 1: '1.00', 12.5: '12.50', 100: '90.00' },
  })
  const user = userEvent.setup()
  renderWallet()

  // The CNY gateways are priced in CNY from the first quote on
  expect(
    await screen.findByRole('button', { name: /¥100(10% OFF)?$/ })
  ).toBeVisible()
  const confirm = screen.getByRole('button', { name: /^Confirm payment / })
  await waitFor(() => expect(confirm).toBeEnabled())
  expect(confirm).toHaveTextContent(/^Confirm payment .*1\.00$/)
  expect(post).toHaveBeenCalledWith(
    '/api/user/direct-pay/amount',
    { cny_amount: 1 },
    expect.anything()
  )

  // A typed amount may carry cents
  const amount = screen.getByRole('spinbutton', { name: 'Custom Amount' })
  await userEvent.clear(amount)
  await userEvent.type(amount, '12.5')
  await waitFor(() =>
    expect(confirm).toHaveTextContent(/^Confirm payment .*12\.50$/)
  )
  await waitFor(() => expect(confirm).toBeEnabled())

  // The preset discount lowers the price of 100, not what it buys
  await user.click(screen.getByRole('button', { name: /¥100(10% OFF)?$/ }))
  await waitFor(() =>
    expect(confirm).toHaveTextContent(/^Confirm payment .*90\.00$/)
  )
  await waitFor(() => expect(confirm).toBeEnabled())

  await user.click(confirm)
  const dialog = await screen.findByRole('alertdialog')
  expect(dialog).toHaveTextContent(/100\.00/)
  expect(dialog).toHaveTextContent(/90\.00/)

  await user.click(screen.getByRole('button', { name: 'Confirm Payment' }))
  await waitFor(() =>
    expect(post).toHaveBeenCalledWith(
      '/api/user/direct-pay/pay',
      { cny_amount: 100, payment_method: 'alipay_direct', is_mobile: false },
      expect.anything()
    )
  )
})
