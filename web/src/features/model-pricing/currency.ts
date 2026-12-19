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
import { formatPricingNumber } from '@/features/system-settings/models/pricing-format'
import type { PriceCurrency } from '@/lib/currency'
import type { CurrencyConfig } from '@/stores/system-config-store'

export type PricingCurrency = {
  label: string
  symbol: string
  exchangeRate: number
}

export const USD_PRICING_CURRENCY: PricingCurrency = {
  label: 'USD',
  symbol: '$',
  exchangeRate: 1,
}

/** The site bills ¥1 the same as $1, so a CNY price needs no conversion. */
export const CNY_PRICING_CURRENCY: PricingCurrency = {
  label: 'CNY',
  symbol: '¥',
  exchangeRate: 1,
}

export function getSitePricingCurrency(
  config: CurrencyConfig
): PricingCurrency | null {
  if (config.quotaDisplayType === 'CNY') {
    return { label: 'CNY', symbol: '¥', exchangeRate: config.usdExchangeRate }
  }
  if (config.quotaDisplayType === 'CUSTOM') {
    const symbol = config.customCurrencySymbol?.trim() || '¤'
    return {
      label: symbol,
      symbol,
      exchangeRate: config.customCurrencyExchangeRate,
    }
  }
  return null
}

export function isValidPricingCurrency(
  currency: PricingCurrency | null
): currency is PricingCurrency {
  return (
    currency !== null &&
    Number.isFinite(currency.exchangeRate) &&
    currency.exchangeRate > 0
  )
}

/**
 * The currency a model's price is entered and shown in. A CNY-priced model is
 * always edited in CNY, as its price is written. Any other model follows the
 * USD / site currency preference.
 */
export function getModelPricingCurrency(
  priceCurrency: PriceCurrency | undefined,
  preference: 'USD' | 'site',
  siteCurrency: PricingCurrency | null
): PricingCurrency {
  if (priceCurrency === 'CNY') return CNY_PRICING_CURRENCY
  if (preference === 'site' && isValidPricingCurrency(siteCurrency)) {
    return siteCurrency
  }
  return USD_PRICING_CURRENCY
}

/**
 * The currency a model's raw billing expression is written in. It is the
 * model's own price currency whatever currency the visual inputs use.
 */
export function getModelPriceCurrency(
  priceCurrency: PriceCurrency | undefined
): PricingCurrency {
  return priceCurrency === 'CNY' ? CNY_PRICING_CURRENCY : USD_PRICING_CURRENCY
}

export function formatPricingAmount(
  value: string | number,
  currency = USD_PRICING_CURRENCY
): string {
  if (value === '') return ''
  const amount = Number(value) * currency.exchangeRate
  if (!Number.isFinite(amount)) return '—'
  return `${currency.symbol}${formatPricingNumber(amount)}`
}
