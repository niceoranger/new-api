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
import { afterEach, describe, expect, it } from 'vitest'

import {
  formatBillingCurrencyFromUSD,
  getModelPriceCurrencyLabel,
  parsePriceCurrency,
} from '@/lib/currency'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

type CurrencyConfig = typeof DEFAULT_CURRENCY_CONFIG

function showCurrency(config: Partial<CurrencyConfig>) {
  useSystemConfigStore
    .getState()
    .setConfig({ currency: { ...DEFAULT_CURRENCY_CONFIG, ...config } })
}

afterEach(() => {
  showCurrency({})
})

describe('model price currency', () => {
  it('reads CNY only from an explicit CNY value', () => {
    expect(parsePriceCurrency('CNY')).toBe('CNY')
    expect(parsePriceCurrency('USD')).toBe('USD')
    expect(parsePriceCurrency(undefined)).toBe('USD')
    expect(parsePriceCurrency('cny')).toBe('USD')
  })

  it('shows a CNY list price with ¥ as written on a console that shows USD', () => {
    showCurrency({ quotaDisplayType: 'USD' })
    expect(formatBillingCurrencyFromUSD(2, { priceCurrency: 'CNY' })).toBe('¥2')
    expect(
      formatBillingCurrencyFromUSD(0.04, {
        priceCurrency: 'CNY',
        digitsLarge: 4,
        digitsSmall: 6,
      })
    ).toBe('¥0.04')
    expect(formatBillingCurrencyFromUSD(2)).toBe('$2')
  })

  it('keeps the number of a CNY list price on a console that shows CNY', () => {
    showCurrency({ quotaDisplayType: 'CNY', usdExchangeRate: 1 })
    expect(formatBillingCurrencyFromUSD(2, { priceCurrency: 'CNY' })).toBe('¥2')
    expect(formatBillingCurrencyFromUSD(2)).toBe('¥2')
  })

  it('labels a CNY-priced model as CNY and follows the console for any other model', () => {
    showCurrency({ quotaDisplayType: 'USD' })
    expect(getModelPriceCurrencyLabel('CNY')).toBe('CNY')
    expect(getModelPriceCurrencyLabel('USD')).toBe('USD')
    showCurrency({ quotaDisplayType: 'TOKENS' })
    expect(getModelPriceCurrencyLabel('CNY')).toBe('CNY')
    expect(getModelPriceCurrencyLabel(undefined)).toBe('USD')
    showCurrency({ quotaDisplayType: 'CNY' })
    expect(getModelPriceCurrencyLabel(undefined)).toBe('CNY')
  })
})
