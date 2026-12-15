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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Sparkles } from 'lucide-react'
import { useCallback, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { Turnstile } from '@/components/turnstile'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { useTurnstile } from '@/features/auth/hooks/use-turnstile'
import { getUserProfile } from '@/features/profile/api'
import { toIntlLocale } from '@/i18n/languages'
import { formatQuota, formatTimestamp } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { useAuthStore } from '@/stores/auth-store'

import { drawLottery, getLotteryStatus } from './api'

export function Lottery() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  // Keep nonzero odds visible even when the chance is below 0.01%.
  const probability = new Intl.NumberFormat(locale, {
    style: 'percent',
    maximumSignificantDigits: 6,
  })
  const queryClient = useQueryClient()
  const setUser = useAuthStore((state) => state.auth.setUser)
  const [turnstileWidgetKey, setTurnstileWidgetKey] = useState(0)
  const {
    isTurnstileEnabled,
    turnstileSiteKey,
    turnstileToken,
    setTurnstileToken,
    validateTurnstile,
  } = useTurnstile()
  const resetTurnstile = useCallback(() => {
    setTurnstileToken('')
    setTurnstileWidgetKey((current) => current + 1)
  }, [setTurnstileToken])
  const clearTurnstileToken = useCallback(
    () => setTurnstileToken(''),
    [setTurnstileToken]
  )
  const query = useQuery({
    queryKey: ['lottery'],
    queryFn: getLotteryStatus,
  })

  const drawMutation = useMutation({
    mutationFn: (token: string) => drawLottery(token),
    onSuccess: (record) => {
      if (record.prize_quota > 0) {
        toast.success(
          t('lottery.won', { prize: formatQuota(record.prize_quota) })
        )
        void getUserProfile()
          .then((profileRes) => {
            if (profileRes.success && profileRes.data) {
              setUser(profileRes.data)
            }
          })
          .catch(() => undefined)
      } else {
        toast(t('lottery.prize.thanks'))
      }
      resetTurnstile()
      void queryClient.invalidateQueries({ queryKey: ['lottery'] })
    },
    onError: (error) => {
      resetTurnstile()
      handleServerError(error)
    },
  })

  const data = query.data
  const lotteryEnabled = data?.enabled !== false
  const prizes = data?.prizes ?? []
  const history = data?.history ?? []

  let historyContent: ReactNode
  if (query.isLoading) {
    historyContent = <Skeleton className='mt-3 h-20 w-full' />
  } else if (query.isError) {
    historyContent = <ErrorState onRetry={() => void query.refetch()} />
  } else if (history.length === 0) {
    historyContent = (
      <p className='text-muted-foreground mt-3 text-sm'>
        {t('lottery.noHistory')}
      </p>
    )
  } else {
    historyContent = (
      <ul className='divide-border mt-2 divide-y'>
        {history.map((record) => (
          <li
            key={record.id}
            className='flex items-center justify-between gap-3 py-2 text-sm'
          >
            <span className='text-muted-foreground text-xs'>
              {record.draw_date} · {formatTimestamp(record.created_at)}
            </span>
            <Badge variant={record.prize_quota > 0 ? 'default' : 'secondary'}>
              {record.prize_quota > 0
                ? formatQuota(record.prize_quota)
                : t('lottery.prize.thanks')}
            </Badge>
          </li>
        ))}
      </ul>
    )
  }

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Daily Lottery')}</SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <div className='space-y-4'>
          <section className='bg-card border-border rounded-xl border p-6'>
            <div className='flex flex-wrap items-center justify-between gap-4'>
              <div>
                <h2 className='text-foreground text-lg font-semibold'>
                  {t('lottery.headline')}
                </h2>
                <p className='text-muted-foreground mt-1 text-sm'>
                  {lotteryEnabled
                    ? t('lottery.desc')
                    : t('Daily lottery is currently disabled')}
                </p>
              </div>
              <Button
                size='lg'
                className='gap-2'
                disabled={
                  !lotteryEnabled ||
                  query.isLoading ||
                  query.isError ||
                  drawMutation.isPending ||
                  data?.drawn_today === true
                }
                onClick={() => {
                  if (!validateTurnstile()) return
                  drawMutation.mutate(turnstileToken)
                }}
              >
                <Sparkles className='size-4' aria-hidden='true' />
                {data?.drawn_today
                  ? t('lottery.drawnToday')
                  : t('lottery.drawNow')}
              </Button>
            </div>
            {isTurnstileEnabled &&
              lotteryEnabled &&
              data?.drawn_today !== true && (
                <div className='mt-4'>
                  <Turnstile
                    key={turnstileWidgetKey}
                    siteKey={turnstileSiteKey}
                    onVerify={setTurnstileToken}
                    onExpire={clearTurnstileToken}
                  />
                </div>
              )}
            {data?.today && (
              <p className='text-primary mt-3 text-sm font-medium'>
                {t('lottery.todayResult', {
                  prize:
                    data.today.prize_quota > 0
                      ? formatQuota(data.today.prize_quota)
                      : t('lottery.prize.thanks'),
                })}
              </p>
            )}
          </section>

          <section className='bg-card border-border rounded-xl border p-5'>
            <h2 className='text-foreground text-sm font-semibold'>
              {t('lottery.prizes')}
            </h2>
            <ul className='mt-3 grid gap-2 sm:grid-cols-2 lg:grid-cols-3'>
              {prizes.map((prize) => (
                <li
                  key={prize.label}
                  className='border-border flex items-center justify-between rounded-lg border px-3 py-2 text-sm'
                >
                  <span className='text-muted-foreground flex flex-col gap-0.5'>
                    {t(prize.label)}
                    {prize.probability_percent != null && (
                      <span className='text-xs tabular-nums'>
                        {probability.format(prize.probability_percent / 100)}
                      </span>
                    )}
                  </span>
                  <span className='text-foreground font-medium tabular-nums'>
                    {prize.quota > 0 ? formatQuota(prize.quota) : '—'}
                  </span>
                </li>
              ))}
            </ul>
          </section>

          <section className='bg-card border-border rounded-xl border p-5'>
            <h2 className='text-foreground text-sm font-semibold'>
              {t('lottery.history')}
            </h2>
            {historyContent}
          </section>
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
