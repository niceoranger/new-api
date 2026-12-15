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
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

export interface LotteryRecord {
  id: number
  user_id: number
  draw_date: string
  prize_label: string
  prize_quota: number
  created_at: number
}

export interface LotteryPrize {
  label: string
  quota: number
  probability_percent?: number
}

export interface LotteryStatus {
  enabled?: boolean
  drawn_today: boolean
  today: LotteryRecord | null
  history: LotteryRecord[]
  prizes: LotteryPrize[]
}

export async function getLotteryStatus(): Promise<LotteryStatus> {
  const res = await api.get<{
    success: boolean
    message?: string
    data?: LotteryStatus
  }>('/api/user/lottery')
  const body = requireServerSuccess(res.data)
  return (
    body.data ?? {
      enabled: true,
      drawn_today: false,
      today: null,
      history: [],
      prizes: [],
    }
  )
}

export async function drawLottery(
  turnstileToken?: string
): Promise<LotteryRecord> {
  const url = turnstileToken
    ? `/api/user/lottery/draw?turnstile=${encodeURIComponent(turnstileToken)}`
    : '/api/user/lottery/draw'
  const res = await api.post<{
    success: boolean
    message?: string
    data?: LotteryRecord
  }>(url)
  const body = requireServerSuccess(res.data)
  if (!body.data) {
    throw new Error('Missing lottery draw record')
  }
  return body.data
}
