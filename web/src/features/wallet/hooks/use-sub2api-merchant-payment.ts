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

import { isApiSuccess, requestSub2ApiMerchantPayment } from '../api'
import type { Sub2ApiMerchantOrder } from '../types'

function isMobileBrowser(): boolean {
  if (typeof navigator === 'undefined') return false
  return /Android|iPhone|iPad|iPod|Mobile/i.test(navigator.userAgent)
}

export function useSub2ApiMerchantPayment() {
  const [processing, setProcessing] = useState(false)
  const [activeOrder, setActiveOrder] = useState<Sub2ApiMerchantOrder | null>(
    null
  )

  const processSub2ApiMerchantPayment = useCallback(
    async (topupAmount: number, paymentType: string) => {
      try {
        setProcessing(true)
        const amount = Math.floor(topupAmount)
        const response = await requestSub2ApiMerchantPayment({
          amount,
          payment_method: paymentType,
          is_mobile: isMobileBrowser(),
        })

        if (!isApiSuccess(response) || !response.data?.trade_no) {
          handleServerError(response, i18next.t('Payment request failed'))
          return false
        }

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

  const clearActiveOrder = useCallback(() => {
    setActiveOrder(null)
  }, [])

  return {
    processing,
    activeOrder,
    processSub2ApiMerchantPayment,
    clearActiveOrder,
  }
}
