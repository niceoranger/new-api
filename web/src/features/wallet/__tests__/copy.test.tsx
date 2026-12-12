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
import { act, render, screen } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { beforeEach, expect, it, vi } from 'vitest'

import { BillingHistoryDialog } from '@/features/wallet/components/dialogs/billing-history-dialog'
import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'

import { RechargeFormCard } from '../components/recharge-form-card'

const i18n = createInstance()

beforeEach(async () => {
  await i18n.use(initReactI18next).init({
    lng: 'zh',
    fallbackLng: false,
    nsSeparator: false,
    resources: { en, zh },
    interpolation: { escapeValue: false },
  })
})

it('translates billing history statuses and updates them when the language changes', async () => {
  vi.spyOn(api, 'get').mockResolvedValue({
    data: {
      success: true,
      data: {
        total: 3,
        items: ['success', 'pending', 'expired'].map((status, id) => ({
          id,
          status,
          amount: 10,
          money: 10,
          trade_no: `order-${id}`,
          payment_method: 'stripe',
          create_time: 1,
        })),
      },
    },
  })
  render(
    <I18nextProvider i18n={i18n}>
      <BillingHistoryDialog open onOpenChange={vi.fn()} />
    </I18nextProvider>
  )
  await screen.findByText('order-0')
  for (const label of ['成功', '待确认', '已过期']) {
    expect(screen.getByText(label)).toBeVisible()
  }
  await act(() => i18n.changeLanguage('en'))
  for (const label of ['Success', 'Pending', 'Expired']) {
    expect(screen.getByText(label)).toBeVisible()
  }
})

it('translates recharge presets, the minimum amount and the confirm button, and updates them when the language changes', async () => {
  render(
    <I18nextProvider i18n={i18n}>
      <RechargeFormCard
        topupInfo={{
          enable_online_topup: true,
          enable_stripe_topup: false,
          pay_methods: [
            { name: '支付宝', type: 'alipay_direct' },
            { name: 'Stripe', type: 'stripe', min_topup: 500 },
          ],
          min_topup: 1,
          stripe_min_topup: 1,
          amount_options: [100, 20],
          discount: {},
        }}
        presetAmounts={[{ value: 100, discount: 0.8 }, { value: 20 }]}
        selectedPreset={null}
        topupAmount={100}
        selectedPaymentMethod={{ name: '支付宝', type: 'alipay_direct' }}
        paymentAmount={584}
        calculating={false}
        redemptionCode=''
        redeeming={false}
        onSelectPreset={vi.fn()}
        onTopupAmountChange={vi.fn()}
        onPaymentMethodSelect={vi.fn()}
        onConfirmPay={vi.fn()}
        onRedemptionCodeChange={vi.fn()}
        onRedeem={vi.fn()}
      />
    </I18nextProvider>
  )
  expect(screen.getByRole('button', { name: /^100/ })).toHaveTextContent(
    /^100优惠 20%$/
  )
  expect(screen.getByRole('button', { name: '20' })).toHaveTextContent(/^20$/)
  expect(screen.getByPlaceholderText('最低 1')).toBeVisible()
  expect(
    screen.getByRole('button', { name: /^确认付款 ¥584\.00$/ })
  ).toBeEnabled()
  // The amount does not reach this method's minimum, so it cannot be chosen
  expect(
    screen.getByRole('button', { name: 'Stripe. 最低充值金额：500' })
  ).toBeDisabled()

  await act(() => i18n.changeLanguage('en'))
  expect(screen.getByRole('button', { name: /^100/ })).toHaveTextContent(
    /^10020% OFF$/
  )
  expect(screen.getByRole('button', { name: '20' })).toHaveTextContent(/^20$/)
  expect(screen.getByPlaceholderText('Minimum 1')).toBeVisible()
  expect(
    screen.getByRole('button', { name: /^Confirm payment .*584\.00$/ })
  ).toBeEnabled()
  expect(
    screen.getByRole('button', { name: 'Stripe. Minimum topup amount: 500' })
  ).toBeDisabled()
})
