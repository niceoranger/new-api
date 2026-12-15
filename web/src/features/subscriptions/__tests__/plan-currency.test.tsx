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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { SubscriptionPurchaseDialog } from '../components/dialogs/subscription-purchase-dialog'
import { SubscriptionsMutateDrawer } from '../components/subscriptions-mutate-drawer'
import { SubscriptionsProvider } from '../components/subscriptions-provider'
import {
  getDefaultPlanCurrency,
  PLAN_FORM_DEFAULTS,
  planToFormValues,
  formValuesToPlanPayload,
} from '../lib'

const plan = {
  ...PLAN_FORM_DEFAULTS,
  id: 1,
  title: 'Monthly',
  price_amount: 99,
  waffo_pancake_product_id: 'PROD_1',
}
const originalConfig = useSystemConfigStore.getState().config
afterEach(() => useSystemConfigStore.getState().setConfig(originalConfig))

it('uses CNY for new plans on CNY sites and preserves the saved currency on edit and submit', () => {
  useSystemConfigStore.getState().setConfig({
    currency: { ...DEFAULT_CURRENCY_CONFIG, quotaDisplayType: 'CNY' },
  })
  const currency = getDefaultPlanCurrency()
  expect(currency).toBe('CNY')
  expect(
    formValuesToPlanPayload({ ...PLAN_FORM_DEFAULTS, currency }).plan.currency
  ).toBe('CNY')
  const edited = planToFormValues({ ...plan, currency: 'USD' })
  expect(edited.currency).toBe('USD')
  expect(formValuesToPlanPayload(edited).plan.currency).toBe('USD')
})

it.each(['CNY', 'USD'])(
  'only shows Pancake for USD plans when buying in %s',
  (currency) => {
    render(
      <QueryClientProvider client={new QueryClient()}>
        <SubscriptionPurchaseDialog
          open
          onOpenChange={vi.fn()}
          enableWaffoPancake
          plan={{ plan: { ...plan, currency } }}
        />
      </QueryClientProvider>
    )
    const button = screen.queryByRole('button', { name: 'Waffo Pancake' })
    if (currency === 'USD') expect(button).toBeEnabled()
    else expect(button).toBeNull()
  }
)

it.each(['CNY', 'USD'])(
  'only lets admins create a Pancake product in USD when editing a %s plan',
  async (currency) => {
    vi.spyOn(api, 'get').mockResolvedValue({
      data: { success: true, data: [] },
    })
    const post = vi.spyOn(api, 'post').mockResolvedValue({
      data: {
        message: 'success',
        data: { product_id: 'PROD_2', product_name: 'Monthly' },
      },
    })
    render(
      <QueryClientProvider client={new QueryClient()}>
        <SubscriptionsProvider>
          <SubscriptionsMutateDrawer
            open
            onOpenChange={vi.fn()}
            currentRow={{ plan: { ...plan, currency } }}
          />
        </SubscriptionsProvider>
      </QueryClientProvider>
    )
    const button = await screen.findByRole('button', { name: '+ Create' })
    if (currency === 'CNY') {
      expect(button).toBeDisabled()
      expect(
        screen.getByText('Waffo Pancake only supports USD plans.')
      ).toBeVisible()
      return
    }
    await userEvent.click(button)
    expect(post).toHaveBeenCalledWith(
      '/api/option/waffo-pancake/subscription-product',
      { name: 'Monthly', amount: '99.00', currency: 'USD' }
    )
  }
)

it.each([
  [6780821, 6780821, true],
  [6780821, 6780820, false],
  [0, 999999999, false],
] as const)(
  'requires quoted cost %i with %i quota available',
  (balance_cost, userQuota, enabled) => {
    useSystemConfigStore.getState().setConfig({
      currency: {
        ...DEFAULT_CURRENCY_CONFIG,
        quotaDisplayType: 'CNY',
        usdExchangeRate: 7.3,
      },
    })
    render(
      <QueryClientProvider client={new QueryClient()}>
        <SubscriptionPurchaseDialog
          open
          onOpenChange={vi.fn()}
          userQuota={userQuota}
          plan={{ plan: { ...plan, currency: 'CNY' }, balance_cost }}
        />
      </QueryClientProvider>
    )
    const button = screen.getByRole('button', { name: 'Pay with Balance' })
    if (enabled) expect(button).toBeEnabled()
    else expect(button).toBeDisabled()
  }
)

it('keeps free plans redeemable at a quoted cost of zero', () => {
  render(
    <QueryClientProvider client={new QueryClient()}>
      <SubscriptionPurchaseDialog
        open
        onOpenChange={vi.fn()}
        userQuota={0}
        plan={{ plan: { ...plan, price_amount: 0 }, balance_cost: 0 }}
      />
    </QueryClientProvider>
  )
  expect(screen.getByRole('button', { name: 'Pay with Balance' })).toBeEnabled()
})
