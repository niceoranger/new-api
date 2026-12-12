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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ComponentProps } from 'react'
import { expect, test, vi } from 'vitest'

import { PAYMENT_TYPES } from '../../constants'
import type { TopupInfo } from '../../types'
import { RechargeFormCard } from '../recharge-form-card'

type RechargeFormCardProps = ComponentProps<typeof RechargeFormCard>

const alipay = { name: '支付宝', type: PAYMENT_TYPES.ALIPAY_DIRECT }
const wechat = { name: '微信支付', type: PAYMENT_TYPES.WXPAY_DIRECT }
const stripe = { name: 'Stripe', type: PAYMENT_TYPES.STRIPE, min_topup: 5 }

const topupInfo: TopupInfo = {
  enable_online_topup: false,
  enable_direct_pay_topup: true,
  direct_pay_min_topup: 1,
  enable_stripe_topup: false,
  pay_methods: [alipay, wechat, stripe],
  min_topup: 1,
  stripe_min_topup: 5,
  amount_options: [10, 20],
  discount: {},
}

function renderCard(overrides: Partial<RechargeFormCardProps> = {}) {
  const props: RechargeFormCardProps = {
    topupInfo,
    presetAmounts: [{ value: 10 }, { value: 20 }],
    selectedPreset: 10,
    onSelectPreset: vi.fn(),
    topupAmount: 10,
    onTopupAmountChange: vi.fn(),
    selectedPaymentMethod: alipay,
    onPaymentMethodSelect: vi.fn(),
    paymentAmount: 71.5,
    calculating: false,
    onConfirmPay: vi.fn(),
    redemptionCode: '',
    onRedemptionCodeChange: vi.fn(),
    onRedeem: vi.fn(),
    redeeming: false,
    ...overrides,
  }
  render(<RechargeFormCard {...props} />)
  return props
}

test('clicking a payment method selects it without confirming the payment', async () => {
  const props = renderCard()

  await userEvent.click(screen.getByRole('button', { name: '微信支付' }))

  expect(props.onPaymentMethodSelect).toHaveBeenCalledExactlyOnceWith(wechat)
  expect(props.onConfirmPay).not.toHaveBeenCalled()
})

test('only the selected payment method is marked as pressed', () => {
  renderCard()

  expect(screen.getByRole('button', { name: '支付宝' })).toHaveAttribute(
    'aria-pressed',
    'true'
  )
  expect(screen.getByRole('button', { name: '微信支付' })).toHaveAttribute(
    'aria-pressed',
    'false'
  )
})

test('clicking the confirm button asks to confirm the payment', async () => {
  const props = renderCard()

  await userEvent.click(
    screen.getByRole('button', { name: /^Confirm payment / })
  )

  expect(props.onConfirmPay).toHaveBeenCalledTimes(1)
})

test('the confirm button stays disabled when no payment method is selected', () => {
  renderCard({ selectedPaymentMethod: undefined })

  expect(
    screen.getByRole('button', { name: /^Confirm payment / })
  ).toBeDisabled()
})

test('the confirm button stays disabled until the gateway quotes a price', () => {
  renderCard({ paymentAmount: 0 })

  const button = screen.getByRole('button', { name: /^Confirm payment / })
  expect(button).toBeDisabled()
  expect(button).toHaveTextContent(/0\.00$/)
})

test('the confirm button stays disabled while the price is being calculated', () => {
  renderCard({ calculating: true })

  const button = screen.getByRole('button', { name: 'Confirm Payment' })
  expect(button).toBeDisabled()
  expect(button).toHaveAttribute('aria-busy', 'true')
})

test('the confirm button stays disabled below the minimum of the selected method', () => {
  renderCard({ selectedPaymentMethod: stripe, topupAmount: 1 })

  expect(
    screen.getByRole('button', { name: /^Confirm payment / })
  ).toBeDisabled()
})

test('a method whose minimum is above the amount cannot be selected', () => {
  renderCard({ topupAmount: 1 })

  expect(
    screen.getByRole('button', {
      name: 'Stripe. Minimum topup amount: 5',
    })
  ).toBeDisabled()
})

test('selecting a Waffo method reports its index and asks to confirm elsewhere', async () => {
  const waffoCard = { name: 'Waffo Card' }
  const waffoBank = { name: 'Waffo Bank' }
  const props = renderCard({
    enableWaffoTopup: true,
    waffoPayMethods: [waffoCard, waffoBank],
    waffoMinTopup: 1,
    onWaffoMethodSelect: vi.fn(),
    selectedPaymentMethod: { name: 'Waffo Bank', type: PAYMENT_TYPES.WAFFO },
    selectedWaffoMethodIndex: 1,
  })

  await userEvent.click(screen.getByRole('button', { name: 'Waffo Card' }))

  expect(props.onWaffoMethodSelect).toHaveBeenCalledExactlyOnceWith(
    waffoCard,
    0
  )
  expect(props.onConfirmPay).not.toHaveBeenCalled()
})

test('only the selected Waffo method is marked as pressed', () => {
  renderCard({
    enableWaffoTopup: true,
    waffoPayMethods: [{ name: 'Waffo Card' }, { name: 'Waffo Bank' }],
    waffoMinTopup: 1,
    onWaffoMethodSelect: vi.fn(),
    selectedPaymentMethod: { name: 'Waffo Bank', type: PAYMENT_TYPES.WAFFO },
    selectedWaffoMethodIndex: 1,
  })

  expect(screen.getByRole('button', { name: 'Waffo Card' })).toHaveAttribute(
    'aria-pressed',
    'false'
  )
  expect(screen.getByRole('button', { name: 'Waffo Bank' })).toHaveAttribute(
    'aria-pressed',
    'true'
  )
})

test('a Waffo method whose minimum is above the amount cannot be selected', () => {
  renderCard({
    enableWaffoTopup: true,
    waffoPayMethods: [{ name: 'Waffo Card' }],
    waffoMinTopup: 50,
    onWaffoMethodSelect: vi.fn(),
  })

  expect(
    screen.getByRole('button', {
      name: 'Waffo Card. Minimum topup amount: 50',
    })
  ).toBeDisabled()
})

test('the confirm button shows the charge of a CNY gateway in CNY', () => {
  renderCard({ selectedPaymentMethod: wechat })

  expect(
    screen.getByRole('button', { name: /^Confirm payment / })
  ).toHaveTextContent(/^Confirm payment .+71\.50$/)
})

test('the confirm button shows the charge of any other gateway without a currency symbol', () => {
  renderCard({ selectedPaymentMethod: stripe })

  expect(
    screen.getByRole('button', { name: /^Confirm payment / })
  ).toHaveTextContent(/^Confirm payment 71\.5$/)
})

test('amounts priced in CNY are shown in CNY together with the minimum', () => {
  renderCard({
    amountsInCny: true,
    topupInfo: { ...topupInfo, amount_unit: 'CNY' },
    paymentAmount: 10,
  })

  expect(screen.getByRole('button', { name: /¥10$/ })).toBeVisible()
  expect(screen.getByRole('button', { name: /¥20$/ })).toBeVisible()
  expect(screen.getByPlaceholderText(/Minimum .*1$/)).toHaveAttribute(
    'step',
    '0.01'
  )
})

test('typing a CNY amount reports it rounded to cents', async () => {
  const props = renderCard({ amountsInCny: true })
  const input = screen.getByRole('spinbutton', { name: 'Custom Amount' })

  await userEvent.clear(input)
  await userEvent.type(input, '12.345')

  expect(props.onTopupAmountChange).toHaveBeenLastCalledWith(12.35)
})

test('a CNY-priced field follows the amount the page rounds it to', () => {
  const { rerender } = render(
    <RechargeFormCard
      topupInfo={{ ...topupInfo, amount_unit: 'CNY' }}
      presetAmounts={[{ value: 10 }, { value: 20 }]}
      selectedPreset={null}
      onSelectPreset={vi.fn()}
      topupAmount={10}
      onTopupAmountChange={vi.fn()}
      selectedPaymentMethod={alipay}
      onPaymentMethodSelect={vi.fn()}
      amountsInCny
      paymentAmount={10}
      calculating={false}
      onConfirmPay={vi.fn()}
      redemptionCode=''
      onRedemptionCodeChange={vi.fn()}
      onRedeem={vi.fn()}
      redeeming={false}
    />
  )

  // The page replaces a typed amount with three decimals by its rounded value
  rerender(
    <RechargeFormCard
      topupInfo={{ ...topupInfo, amount_unit: 'CNY' }}
      presetAmounts={[{ value: 10 }, { value: 20 }]}
      selectedPreset={null}
      onSelectPreset={vi.fn()}
      topupAmount={12.35}
      onTopupAmountChange={vi.fn()}
      selectedPaymentMethod={alipay}
      onPaymentMethodSelect={vi.fn()}
      amountsInCny
      paymentAmount={12.35}
      calculating={false}
      onConfirmPay={vi.fn()}
      redemptionCode=''
      onRedemptionCodeChange={vi.fn()}
      onRedeem={vi.fn()}
      redeeming={false}
    />
  )

  expect(screen.getByRole('spinbutton', { name: 'Custom Amount' })).toHaveValue(
    12.35
  )
})

test('the minimum of a method is shown in its own unit', () => {
  renderCard({
    topupAmount: 1,
    topupInfo: {
      ...topupInfo,
      amount_unit: 'CNY',
      pay_methods: [alipay, { ...wechat, min_topup: 50 }, stripe],
    },
  })

  expect(
    screen.getByRole('button', {
      name: /^微信支付\. Minimum topup amount: .*50$/,
    })
  ).toBeDisabled()
  // Stripe is not priced in CNY: its minimum stays a number of units
  expect(
    screen.getByRole('button', { name: 'Stripe. Minimum topup amount: 5' })
  ).toBeDisabled()
})

test('switching to a gateway priced in units drops the cents of the amount', async () => {
  const props: RechargeFormCardProps = {
    topupInfo,
    presetAmounts: [{ value: 10 }, { value: 20 }],
    selectedPreset: null,
    onSelectPreset: vi.fn(),
    topupAmount: 12.5,
    onTopupAmountChange: vi.fn(),
    selectedPaymentMethod: alipay,
    onPaymentMethodSelect: vi.fn(),
    amountsInCny: true,
    paymentAmount: 12.5,
    calculating: false,
    onConfirmPay: vi.fn(),
    redemptionCode: '',
    onRedemptionCodeChange: vi.fn(),
    onRedeem: vi.fn(),
    redeeming: false,
  }
  const { rerender } = render(<RechargeFormCard {...props} />)
  const input = screen.getByRole('spinbutton', { name: 'Custom Amount' })
  await userEvent.clear(input)
  await userEvent.type(input, '12.5')
  expect(input).toHaveValue(12.5)

  // The page floors the amount when a whole-unit gateway takes over
  rerender(
    <RechargeFormCard
      {...props}
      topupAmount={12}
      selectedPaymentMethod={stripe}
      amountsInCny={false}
      paymentAmount={12}
    />
  )
  expect(input).toHaveValue(12)
})
