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
import { act, render, screen, within, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { DirectPayDialog } from '../direct-pay-dialog'

const order = {
  trade_no: 'SUBUSR001',
  payment_method: 'alipay_direct',
  amount: 1,
  money: 99,
  status: 'pending',
  qr_code: 'pay-here',
}

it.each([
  ['expired', 'payment.direct.orderExpired'],
  ['success', 'payment.direct.subscriptionPaySuccess'],
  ['paid_pending_review', 'Payment received, awaiting review'],
])(
  'asks for confirmation and respects the server outcome %s',
  async (status, message) => {
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: { success: true, data: { trade_no: order.trade_no, status } },
    })
    const onPaid = vi.fn()
    render(<DirectPayDialog order={order} onClose={vi.fn()} onPaid={onPaid} />)
    await userEvent.click(screen.getByRole('button', { name: 'Cancel Order' }))
    expect(post).not.toHaveBeenCalled()
    const confirm = within(await screen.findByRole('alertdialog'))
    await userEvent.click(confirm.getByRole('button', { name: 'Confirm' }))
    expect(await screen.findByText(message)).toBeVisible()
    expect(post).toHaveBeenCalledWith(
      '/api/subscription/direct-pay/order/SUBUSR001/cancel'
    )
    expect(onPaid).toHaveBeenCalledTimes(status === 'success' ? 1 : 0)
    expect(screen.queryByRole('button', { name: 'Cancel Order' })).toBeNull()
  }
)

it('keeps an unconfirmed order available for rechecking after a cancellation error', async () => {
  vi.spyOn(api, 'post').mockResolvedValue({
    data: { success: false, message: 'Gateway busy' },
  })
  const get = vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: { trade_no: order.trade_no, status: 'success' },
    },
  })
  const onPaid = vi.fn()
  render(<DirectPayDialog order={order} onClose={vi.fn()} onPaid={onPaid} />)
  await userEvent.click(screen.getByRole('button', { name: 'Cancel Order' }))
  await userEvent.click(
    within(await screen.findByRole('alertdialog')).getByRole('button', {
      name: 'Confirm',
    })
  )
  await waitFor(() => expect(screen.queryByRole('alertdialog')).toBeNull())
  await userEvent.click(
    screen.getByRole('button', { name: 'payment.direct.checkNow' })
  )
  expect(get).toHaveBeenCalledWith(
    '/api/subscription/direct-pay/order/SUBUSR001',
    expect.anything()
  )
  await waitFor(() => expect(onPaid).toHaveBeenCalledOnce())
})

it('does not offer subscription cancellation for wallet top-ups', () => {
  render(
    <DirectPayDialog
      order={{ ...order, trade_no: 'TOPUP001' }}
      onClose={vi.fn()}
      onPaid={vi.fn()}
    />
  )
  expect(screen.queryByRole('button', { name: 'Cancel Order' })).toBeNull()
})

it('waits for payment confirmation even if the local expiry timer fires during cancellation', async () => {
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
  try {
    let finish!: () => void
    const pending = new Promise<void>((resolve) => {
      finish = resolve
    })
    vi.spyOn(api, 'post').mockImplementation(async () => {
      await pending
      return {
        data: {
          success: true,
          data: { trade_no: order.trade_no, status: 'success' },
        },
      }
    })
    const onPaid = vi.fn()
    render(
      <DirectPayDialog
        order={{ ...order, expires_at: '2000-01-01T00:00:00Z' }}
        onClose={vi.fn()}
        onPaid={onPaid}
      />
    )
    await userEvent.click(screen.getByRole('button', { name: 'Cancel Order' }))
    await userEvent.click(
      within(await screen.findByRole('alertdialog')).getByRole('button', {
        name: 'Confirm',
      })
    )
    await act(async () => {
      await vi.advanceTimersByTimeAsync(3000)
    })
    await act(async () => {
      finish()
    })
    expect(
      await screen.findByText('payment.direct.subscriptionPaySuccess')
    ).toBeVisible()
    expect(onPaid).toHaveBeenCalledOnce()
  } finally {
    vi.useRealTimers()
  }
})
