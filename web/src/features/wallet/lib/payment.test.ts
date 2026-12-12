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
import { formatPayMoney, formatTopUpAmount, parseCnyAmount } from './format'
import {
  dispatchSelectedPayment,
  getMinTopupForMethod,
  isCnyPayment,
  isCnyPricedTopUp,
  isStripePayment,
  isDirectPayPayment,
  isWaffoPayment,
  isWaffoPancakePayment,
  topUpAmountFields,
} from './payment'

describe('payment type classification', () => {
  test('keeps Waffo and Waffo Pancake on their dedicated flows', () => {
    expect(isWaffoPayment(PAYMENT_TYPES.WAFFO)).toBe(true)
    expect(isWaffoPayment(PAYMENT_TYPES.WAFFO_PANCAKE)).toBe(false)
    expect(isWaffoPancakePayment(PAYMENT_TYPES.WAFFO_PANCAKE)).toBe(true)
    expect(isWaffoPancakePayment(PAYMENT_TYPES.WAFFO)).toBe(false)
    expect(isStripePayment(PAYMENT_TYPES.STRIPE)).toBe(true)
    expect(isDirectPayPayment(PAYMENT_TYPES.ALIPAY_DIRECT)).toBe(true)
    expect(isDirectPayPayment(PAYMENT_TYPES.WXPAY_DIRECT)).toBe(true)
    expect(isDirectPayPayment(PAYMENT_TYPES.ALIPAY)).toBe(false)
  })

  test('charges CNY on Epay and the official Alipay / WeChat Pay gateways only', () => {
    expect(isCnyPayment(PAYMENT_TYPES.ALIPAY)).toBe(true)
    expect(isCnyPayment(PAYMENT_TYPES.WECHAT)).toBe(true)
    expect(isCnyPayment(PAYMENT_TYPES.ALIPAY_DIRECT)).toBe(true)
    expect(isCnyPayment(PAYMENT_TYPES.WXPAY_DIRECT)).toBe(true)
    expect(isCnyPayment(PAYMENT_TYPES.STRIPE)).toBe(false)
    expect(isCnyPayment(PAYMENT_TYPES.WAFFO)).toBe(false)
    expect(isCnyPayment(PAYMENT_TYPES.WAFFO_PANCAKE)).toBe(false)
  })
})

describe('payment charge formatting', () => {
  test('prints a CNY gateway charge as CNY', () => {
    expect(formatPayMoney(71.5, PAYMENT_TYPES.ALIPAY_DIRECT, 'zh')).toBe(
      '¥71.50'
    )
  })

  test('prints the charge of any other gateway without a currency symbol', () => {
    expect(formatPayMoney(71.5, PAYMENT_TYPES.STRIPE, 'zh')).toBe('71.5')
    expect(formatPayMoney(71.5, undefined, 'zh')).toBe('71.5')
  })

  test('keeps four decimals of an amount below one', () => {
    expect(formatPayMoney(0.0098, undefined, 'en')).toBe('0.0098')
    expect(formatPayMoney(0.5, PAYMENT_TYPES.STRIPE, 'en')).toBe('0.5')
  })

  test('prints a dash when the gateway answered without a number', () => {
    expect(formatPayMoney(Number.NaN, PAYMENT_TYPES.ALIPAY_DIRECT, 'zh')).toBe(
      '-'
    )
  })

  test('prints a top-up amount priced in CNY in CNY', () => {
    expect(formatTopUpAmount(10, true, 'zh')).toBe('¥10')
    expect(formatTopUpAmount(10.5, true, 'zh')).toBe('¥10.5')
  })

  test('prints a top-up amount in units as a plain number', () => {
    expect(formatTopUpAmount(1430, false, 'en')).toBe('1,430')
  })
})

describe('CNY amount input', () => {
  test.each([
    { typed: '10', want: 10 },
    { typed: '10.', want: 10 },
    { typed: '12.34', want: 12.34 },
    { typed: '12.345', want: 12.35 },
    { typed: '10.505', want: 10.51 },
    { typed: '9.999', want: 10 },
    { typed: '0.009', want: 0.01 },
  ])('reads $typed as $want', ({ typed, want }) => {
    expect(parseCnyAmount(typed)).toBe(want)
  })

  test('reads text that is not an amount as 0', () => {
    expect(parseCnyAmount('')).toBe(0)
    expect(parseCnyAmount('.')).toBe(0)
    expect(parseCnyAmount('abc')).toBe(0)
  })
})

describe('CNY-priced top-ups', () => {
  test('prices the CNY gateways in CNY on a console that shows money in CNY only', () => {
    expect(isCnyPricedTopUp('CNY', PAYMENT_TYPES.ALIPAY_DIRECT)).toBe(true)
    expect(isCnyPricedTopUp('CNY', PAYMENT_TYPES.ALIPAY)).toBe(true)
    expect(isCnyPricedTopUp('CNY', PAYMENT_TYPES.STRIPE)).toBe(false)
    expect(isCnyPricedTopUp('CNY', PAYMENT_TYPES.WAFFO)).toBe(false)
    expect(isCnyPricedTopUp('CNY', undefined)).toBe(false)
    expect(isCnyPricedTopUp('USD', PAYMENT_TYPES.ALIPAY_DIRECT)).toBe(false)
  })

  test('sends the CNY amount rounded to two decimals', () => {
    expect(topUpAmountFields(10, true)).toEqual({ cny_amount: 10 })
    expect(topUpAmountFields(12.34, true)).toEqual({ cny_amount: 12.34 })
    expect(topUpAmountFields(0.1 + 0.2, true)).toEqual({ cny_amount: 0.3 })
  })

  test('sends whole units for a top-up that is not priced in CNY', () => {
    expect(topUpAmountFields(10, false)).toEqual({ amount: 10 })
    expect(topUpAmountFields(10.9, false)).toEqual({ amount: 10 })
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

  test('dispatches official gateway payment methods to dedicated processor', async () => {
    const calls: string[] = []
    const success = await dispatchSelectedPayment(
      { name: '支付宝', type: PAYMENT_TYPES.ALIPAY_DIRECT },
      50,
      null,
      {
        regular: async () => {
          calls.push('regular')
          return false
        },
        waffo: async () => false,
        waffoPancake: async () => false,
        directPay: async (amount, paymentType) => {
          calls.push(`direct:${amount}:${paymentType}`)
          return true
        },
      }
    )

    expect(success).toBe(true)
    expect(calls).toEqual(['direct:50:alipay_direct'])
  })
})

describe('payment method helpers', () => {
  test('resolves per-method minimum top-up amounts', () => {
    const info = {
      enable_online_topup: true,
      min_topup: 10,
      stripe_min_topup: 20,
      enable_direct_pay_topup: true,
      direct_pay_min_topup: 5,
      waffo_min_topup: 15,
      waffo_pancake_min_topup: 25,
    } as TopupInfo

    expect(
      getMinTopupForMethod(info, {
        name: 'Alipay',
        type: PAYMENT_TYPES.ALIPAY_DIRECT,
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
        type: PAYMENT_TYPES.WXPAY_DIRECT,
        min_topup: 8,
      })
    ).toBe(8)
  })

  test('maps official gateway and newer payment methods to display labels', () => {
    expect(getPaymentMethodName('alipay_direct')).toBe('Alipay')
    expect(getPaymentMethodName('wxpay_direct')).toBe('WeChat Pay')
    expect(getPaymentMethodName('waffo_pancake')).toBe('Waffo Pancake')
    expect(getPaymentMethodName('balance')).toBe('Balance')
  })
})
