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
import { act, renderHook } from '@testing-library/react'
import { describe, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { PAYMENT_TYPES } from '../constants'
import type { AmountResponse } from '../types'
import { requestPaymentAmount, usePayment } from './use-payment'

describe('payment amount routing', () => {
  test('uses the dedicated Waffo amount calculator', async () => {
    const calls: string[] = []
    const amount = await requestPaymentAmount(120, PAYMENT_TYPES.WAFFO, {
      regular: async () => {
        calls.push('regular')
        return { success: true, data: '1' }
      },
      stripe: async () => {
        calls.push('stripe')
        return { success: true, data: '2' }
      },
      waffo: async (request) => {
        calls.push(`waffo:${request.amount}`)
        return { success: true, data: '18.75' }
      },
      waffoPancake: async () => {
        calls.push('pancake')
        return { success: true, data: '4' }
      },
    })

    expect(amount).toBe(18.75)
    expect(calls).toEqual(['waffo:120'])
  })

  test('asks a CNY gateway for the CNY amount of a top-up priced in CNY', async () => {
    const requests: string[] = []
    const amount = await requestPaymentAmount(
      10,
      PAYMENT_TYPES.ALIPAY_DIRECT,
      {
        regular: async () => ({ success: true, data: '0' }),
        stripe: async () => ({ success: true, data: '0' }),
        waffo: async () => ({ success: true, data: '0' }),
        waffoPancake: async () => ({ success: true, data: '0' }),
        directPay: async (request) => {
          requests.push(JSON.stringify(request))
          return { success: true, data: '10.00' }
        },
      },
      true
    )

    expect(amount).toBe(10)
    expect(requests).toEqual(['{"cny_amount":10}'])
  })
})

describe('payment amount state', () => {
  test('keeps the newest quote when an older request resolves after it', async () => {
    const pendingQuotes: Array<(response: { data: AmountResponse }) => void> =
      []
    vi.spyOn(api, 'post').mockImplementation(
      () =>
        new Promise((resolve) => {
          pendingQuotes.push(resolve)
        })
    )
    const { result } = renderHook(() => usePayment())

    let olderQuote = Promise.resolve(0)
    let newerQuote = Promise.resolve(0)
    act(() => {
      olderQuote = result.current.calculatePaymentAmount(
        100,
        PAYMENT_TYPES.ALIPAY_DIRECT
      )
      newerQuote = result.current.calculatePaymentAmount(
        10,
        PAYMENT_TYPES.ALIPAY_DIRECT
      )
    })
    expect(result.current.calculating).toBe(true)

    await act(async () => {
      pendingQuotes[1]({ data: { success: true, data: '71.50' } })
      await newerQuote
    })
    expect(result.current.amount).toBe(71.5)
    expect(result.current.calculating).toBe(false)

    await act(async () => {
      pendingQuotes[0]({ data: { success: true, data: '715.00' } })
      await olderQuote
    })
    expect(result.current.amount).toBe(71.5)
    expect(result.current.calculating).toBe(false)
  })
})
