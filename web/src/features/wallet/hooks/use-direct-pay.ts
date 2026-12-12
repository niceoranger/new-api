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
import i18next from 'i18next'
import { useCallback, useState } from 'react'

import { handleServerError } from '@/lib/handle-server-error'

import { isApiSuccess, requestDirectPayPayment } from '../api'
import { topUpAmountFields } from '../lib'
import type { DirectPayOrder } from '../types'

const PENDING_DIRECT_PAY_STORAGE_KEY = 'direct_pay_pending_order'

function isMobileBrowser(): boolean {
  if (typeof navigator === 'undefined') return false
  return /Android|iPhone|iPad|iPod|Mobile/i.test(navigator.userAgent)
}

export function savePendingDirectPayOrder(order: DirectPayOrder): void {
  try {
    window.sessionStorage.setItem(
      PENDING_DIRECT_PAY_STORAGE_KEY,
      JSON.stringify({
        trade_no: order.trade_no,
        money: order.money,
        amount: order.amount,
        payment_method: order.payment_method,
        expires_at: order.expires_at,
      })
    )
  } catch {
    // Ignore storage quota / private mode failures.
  }
}

function readPendingDirectPayOrder(tradeNo: string): DirectPayOrder | null {
  try {
    const raw = window.sessionStorage.getItem(PENDING_DIRECT_PAY_STORAGE_KEY)
    if (!raw) return null
    const parsed = JSON.parse(raw) as Partial<DirectPayOrder>
    if (parsed?.trade_no === tradeNo) {
      return {
        trade_no: tradeNo,
        amount: Number(parsed.amount || 0),
        money: Number(parsed.money || 0),
        payment_method: parsed.payment_method || 'alipay_direct',
        status: 'pending',
        expires_at: parsed.expires_at,
        resuming: true,
      }
    }
  } catch {
    // Ignore parse errors.
  }
  return null
}

export function clearPendingDirectPayOrder(): void {
  try {
    window.sessionStorage.removeItem(PENDING_DIRECT_PAY_STORAGE_KEY)
  } catch {
    // Ignore storage errors.
  }
}

export function useDirectPayPayment() {
  const [processing, setProcessing] = useState(false)
  const [activeOrder, setActiveOrder] = useState<DirectPayOrder | null>(null)

  const processDirectPayPayment = useCallback(
    async (topupAmount: number, paymentType: string, pricedInCny = false) => {
      try {
        setProcessing(true)
        const response = await requestDirectPayPayment({
          ...topUpAmountFields(topupAmount, pricedInCny),
          payment_method: paymentType,
          is_mobile: isMobileBrowser(),
        })

        if (!isApiSuccess(response) || !response.data?.trade_no) {
          handleServerError(response, i18next.t('Payment request failed'))
          return false
        }

        savePendingDirectPayOrder(response.data)
        setActiveOrder(response.data)
        return true
      } catch (error) {
        handleServerError(error, i18next.t('Payment request failed'))
        return false
      } finally {
        setProcessing(false)
      }
    },
    []
  )

  const resumeOrder = useCallback((tradeNo: string) => {
    const trimmed = tradeNo.trim()
    if (!trimmed) return
    const restored = readPendingDirectPayOrder(trimmed)
    setActiveOrder(
      restored ?? {
        trade_no: trimmed,
        amount: 0,
        money: 0,
        payment_method: 'alipay_direct',
        status: 'pending',
        resuming: true,
      }
    )
  }, [])

  const clearActiveOrder = useCallback(() => {
    clearPendingDirectPayOrder()
    setActiveOrder(null)
  }, [])

  return {
    processing,
    activeOrder,
    processDirectPayPayment,
    resumeOrder,
    clearActiveOrder,
  }
}
