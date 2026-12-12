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
import type { TFunction } from 'i18next'

import { formatNumber } from '@/lib/format'

import { DEFAULT_DISCOUNT_RATE } from '../constants'
import { isCnyPayment } from './payment'

// ============================================================================
// Wallet-specific Formatting Functions
// ============================================================================

/**
 * Read a CNY amount the user typed, rounded half-up to whole cents. The
 * rounding works on the typed digits, so it does not depend on how a decimal
 * happens to be stored as a floating point number. Text that is not a decimal
 * reads as 0.
 */
export function parseCnyAmount(value: string): number {
  const match = /^(\d+)(?:\.(\d*))?$/.exec(value.trim())
  if (!match) {
    return 0
  }
  const decimals = (match[2] ?? '').padEnd(3, '0')
  const cents =
    Number(decimals.slice(0, 2)) + (Number(decimals[2]) >= 5 ? 1 : 0)
  return Number(match[1]) + cents / 100
}

/**
 * Format an amount the user picks to top up: in CNY when top-ups are priced
 * in CNY, as a plain number of units otherwise.
 */
export function formatTopUpAmount(
  amount: number,
  pricedInCny: boolean,
  locale?: Intl.LocalesArgument
): string {
  if (!pricedInCny) {
    return formatNumber(amount, locale)
  }
  if (!Number.isFinite(amount)) {
    return '-'
  }
  return new Intl.NumberFormat(locale, {
    style: 'currency',
    currency: 'CNY',
    minimumFractionDigits: 0,
    maximumFractionDigits: 2,
  }).format(amount)
}

/**
 * Format Creem price with currency symbol (USD/EUR)
 */
export function formatCreemPrice(
  price: number,
  currency: 'USD' | 'EUR'
): string {
  const symbol = currency === 'EUR' ? '€' : '$'
  return `${symbol}${price.toFixed(2)}`
}

/**
 * Format large quota numbers with K/M suffix
 */
export function formatQuotaShort(quota: number): string {
  if (quota >= 1000000) {
    return `${(quota / 1000000).toFixed(1)}M`
  }
  if (quota >= 1000) {
    return `${(quota / 1000).toFixed(1)}K`
  }
  return quota.toString()
}

/**
 * Get discount label for display (e.g., "20% OFF")
 */
export function getDiscountLabel(discount: number, t: TFunction): string {
  if (discount >= DEFAULT_DISCOUNT_RATE) {
    return ''
  }
  const off = Math.round((1 - discount) * 100)
  return t('{{percent}}% OFF', { percent: off })
}

/**
 * Format the money a payment gateway charges. CNY gateways always collect CNY
 * whatever currency the console uses for wallet quota; the other gateways
 * charge a currency the console is not told, so their charge stays without a
 * symbol.
 */
export function formatPayMoney(
  amount: number,
  paymentType: string | undefined,
  locale?: Intl.LocalesArgument
): string {
  if (!Number.isFinite(amount)) return '-'

  if (paymentType && isCnyPayment(paymentType)) {
    return new Intl.NumberFormat(locale, {
      style: 'currency',
      currency: 'CNY',
    }).format(amount)
  }

  return new Intl.NumberFormat(locale, {
    minimumFractionDigits: 0,
    maximumFractionDigits: Math.abs(amount) >= 1 ? 2 : 4,
  }).format(amount)
}
