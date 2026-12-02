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
import { describe, expect, test } from 'vitest'

import { PAYMENT_TYPES } from '../constants'
import type { TopupInfo } from '../types'
import { getPaymentMethodName } from './billing'
import {
  dispatchSelectedPayment,
  getMinTopupForMethod,
  isStripePayment,
  isSub2ApiMerchantPayment,
  isWaffoPayment,
  isWaffoPancakePayment,
} from './payment'

describe('payment type classification', () => {
  test('keeps Waffo and Waffo Pancake on their dedicated flows', () => {
    expect(isWaffoPayment(PAYMENT_TYPES.WAFFO)).toBe(true)
    expect(isWaffoPayment(PAYMENT_TYPES.WAFFO_PANCAKE)).toBe(false)
    expect(isWaffoPancakePayment(PAYMENT_TYPES.WAFFO_PANCAKE)).toBe(true)
    expect(isWaffoPancakePayment(PAYMENT_TYPES.WAFFO)).toBe(false)
    expect(isStripePayment(PAYMENT_TYPES.STRIPE)).toBe(true)
    expect(isSub2ApiMerchantPayment(PAYMENT_TYPES.SUB2API_ALIPAY)).toBe(true)
    expect(isSub2ApiMerchantPayment(PAYMENT_TYPES.SUB2API_WXPAY)).toBe(true)
    expect(isSub2ApiMerchantPayment(PAYMENT_TYPES.ALIPAY)).toBe(false)
  })
})

describe('payment dispatch', () => {
  test('keeps the selected Waffo method index through confirmation', async () => {
    const calls: string[] = []
    const success = await dispatchSelectedPayment(
      { name: 'Waffo Card', type: PAYMENT_TYPES.WAFFO },
      120,
      3,
      {
        regular: async () => {
          calls.push('regular')
          return false
        },
        waffo: async (amount, index) => {
          calls.push(`waffo:${amount}:${index}`)
          return true
        },
        waffoPancake: async () => {
          calls.push('pancake')
          return false
        },
      }
    )

    expect(success).toBe(true)
    expect(calls).toEqual(['waffo:120:3'])
  })

  test('does not create a Waffo order without a selected method index', async () => {
    let called = false
    const success = await dispatchSelectedPayment(
      { name: 'Waffo Card', type: PAYMENT_TYPES.WAFFO },
      120,
      null,
      {
        regular: async () => false,
        waffo: async () => {
          called = true
          return true
        },
        waffoPancake: async () => false,
      }
    )

    expect(success).toBe(false)
    expect(called).toBe(false)
  })

  test('dispatches Sub2API merchant payment methods to dedicated processor', async () => {
    const calls: string[] = []
    const success = await dispatchSelectedPayment(
      { name: '支付宝', type: PAYMENT_TYPES.SUB2API_ALIPAY },
      50,
      null,
      {
        regular: async () => {
          calls.push('regular')
          return false
        },
        waffo: async () => false,
        waffoPancake: async () => false,
        sub2apiMerchant: async (amount, paymentType) => {
          calls.push(`sub2api:${amount}:${paymentType}`)
          return true
        },
      }
    )

    expect(success).toBe(true)
    expect(calls).toEqual(['sub2api:50:sub2api_alipay'])
  })
})

describe('payment method helpers', () => {
  test('resolves per-method minimum top-up amounts', () => {
    const info = {
      enable_online_topup: true,
      min_topup: 10,
      stripe_min_topup: 20,
      enable_sub2api_merchant_topup: true,
      sub2api_merchant_min_topup: 5,
      waffo_min_topup: 15,
      waffo_pancake_min_topup: 25,
    } as TopupInfo

    expect(
      getMinTopupForMethod(info, {
        name: 'Alipay',
        type: PAYMENT_TYPES.SUB2API_ALIPAY,
      })
    ).toBe(5)
    expect(
      getMinTopupForMethod(info, {
        name: 'Stripe',
        type: PAYMENT_TYPES.STRIPE,
      })
    ).toBe(20)
    expect(
      getMinTopupForMethod(info, {
        name: 'Custom',
        type: PAYMENT_TYPES.SUB2API_WXPAY,
        min_topup: 8,
      })
    ).toBe(8)
  })

  test('maps sub2api and newer payment methods to display labels', () => {
    expect(getPaymentMethodName('sub2api_alipay')).toBe('Alipay')
    expect(getPaymentMethodName('sub2api_wxpay')).toBe('WeChat Pay')
    expect(getPaymentMethodName('waffo_pancake')).toBe('Waffo Pancake')
    expect(getPaymentMethodName('balance')).toBe('Balance')
  })
})
