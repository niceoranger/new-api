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
import { ArrowRight, Gift, Link2, Users } from 'lucide-react'
import { useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { CopyButton } from '@/components/copy-button'
import { ErrorState } from '@/components/error-state'
import { SectionPageLayout } from '@/components/layout'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { getAffCode } from '@/features/affiliate/api'
import { getUserProfile } from '@/features/profile/api'
import { transferAffiliateQuota } from '@/features/wallet/api'
import { toIntlLocale } from '@/i18n/languages'
import {
  formatNumber,
  formatQuota,
  parseQuotaFromDollars,
  quotaUnitsToDollars,
} from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'
import { useAuthStore } from '@/stores/auth-store'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

export function Affiliate() {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const queryClient = useQueryClient()
  const setUser = useAuthStore((state) => state.auth.setUser)
  const currencyConfig = useSystemConfigStore((state) => state.config.currency)
  const [amount, setAmount] = useState('')

  const profileQuery = useQuery({
    queryKey: ['affiliate', 'profile'],
    queryFn: async () => requireServerSuccess(await getUserProfile()),
  })
  // Creating the code is idempotent server-side: it returns the existing code
  // or generates one on first visit.
  const codeQuery = useQuery({
    queryKey: ['affiliate', 'code'],
    queryFn: getAffCode,
  })
  const profile = profileQuery.data?.data
  const affCode = codeQuery.data || profile?.aff_code || ''
  const inviteLink = affCode
    ? `${window.location.origin}/sign-up?aff=${encodeURIComponent(affCode)}`
    : ''

  const transferMutation = useMutation({
    mutationFn: async (quota: number) =>
      requireServerSuccess(await transferAffiliateQuota({ quota })),
    onSuccess: () => {
      toast.success(t('affiliate.transferred'))
      setAmount('')
      void queryClient.invalidateQueries({ queryKey: ['affiliate'] })
      void queryClient.invalidateQueries({ queryKey: ['user-profile'] })
      void getUserProfile()
        .then((profileRes) => {
          if (profileRes.success && profileRes.data) {
            setUser(profileRes.data)
          }
        })
        .catch(() => undefined)
    },
    onError: (error) => handleServerError(error),
  })

  const transferableQuota = profile?.aff_quota ?? 0
  const minimumQuota = Math.ceil(
    currencyConfig.quotaPerUnit > 0
      ? currencyConfig.quotaPerUnit
      : DEFAULT_CURRENCY_CONFIG.quotaPerUnit
  )
  const parsedDollars = Number(amount)
  const transferQuota =
    Number.isFinite(parsedDollars) && parsedDollars > 0
      ? parseQuotaFromDollars(parsedDollars)
      : 0
  const canTransfer =
    transferQuota >= minimumQuota && transferQuota <= transferableQuota

  let inviteContent: ReactNode
  if (codeQuery.isLoading && !inviteLink) {
    inviteContent = <Skeleton className='mt-3 h-10 w-full' />
  } else if (inviteLink) {
    inviteContent = (
      <div className='border-border bg-muted/40 mt-3 flex items-center gap-2 rounded-lg border px-3 py-2'>
        <Link2
          className='text-muted-foreground size-4 shrink-0'
          aria-hidden='true'
        />
        <code className='text-foreground min-w-0 flex-1 truncate font-mono text-xs'>
          {inviteLink}
        </code>
        <CopyButton
          value={inviteLink}
          variant='ghost'
          size='icon'
          className='text-muted-foreground size-7 shrink-0'
        />
      </div>
    )
  } else {
    inviteContent = (
      <ErrorState
        className='mt-3'
        onRetry={() => {
          void codeQuery.refetch()
          void profileQuery.refetch()
        }}
      />
    )
  }

  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>{t('Affiliate')}</SectionPageLayout.Title>
      <SectionPageLayout.Content>
        <div className='space-y-4'>
          <div className='grid gap-3 sm:grid-cols-3'>
            {[
              {
                icon: Users,
                label: t('affiliate.invited'),
                value: formatNumber(profile?.aff_count ?? 0, locale),
              },
              {
                icon: Gift,
                label: t('affiliate.pending'),
                value: formatQuota(transferableQuota),
              },
              {
                icon: Gift,
                label: t('affiliate.earned'),
                value: formatQuota(profile?.aff_history_quota ?? 0),
              },
            ].map((card) => (
              <div
                key={card.label}
                className='bg-card border-border rounded-xl border p-4'
              >
                <p className='text-muted-foreground flex items-center gap-1.5 text-xs'>
                  <card.icon className='size-3.5' aria-hidden='true' />
                  {card.label}
                </p>
                {profileQuery.isLoading ? (
                  <Skeleton className='mt-2 h-7 w-24' />
                ) : (
                  <p className='text-foreground mt-1 text-[22px] font-bold tabular-nums'>
                    {card.value}
                  </p>
                )}
              </div>
            ))}
          </div>

          <section className='bg-card border-border rounded-xl border p-5'>
            <h2 className='text-foreground text-sm font-semibold'>
              {t('affiliate.linkTitle')}
            </h2>
            <p className='text-muted-foreground mt-1 text-xs'>
              {t('affiliate.linkDesc')}
            </p>
            {inviteContent}
          </section>

          <section className='bg-card border-border rounded-xl border p-5'>
            <h2 className='text-foreground text-sm font-semibold'>
              {t('affiliate.transferTitle')}
            </h2>
            <p className='text-muted-foreground mt-1 text-xs'>
              {t('affiliate.transferDesc')} ({t('Minimum:')}{' '}
              {formatQuota(minimumQuota)})
            </p>
            <div className='mt-3 flex flex-wrap items-center gap-2'>
              <Input
                value={amount}
                onChange={(event) => setAmount(event.target.value)}
                inputMode='decimal'
                placeholder={t('Transfer Amount')}
                aria-label={t('affiliate.transferTitle')}
                className='w-48'
              />
              <Button
                disabled={transferMutation.isPending || !canTransfer}
                onClick={() => transferMutation.mutate(transferQuota)}
              >
                {t('affiliate.transferAction')}
                <ArrowRight className='size-4' aria-hidden='true' />
              </Button>
              <Button
                variant='ghost'
                size='sm'
                onClick={() =>
                  setAmount(String(quotaUnitsToDollars(transferableQuota)))
                }
                disabled={transferableQuota < minimumQuota}
              >
                {t('affiliate.transferAll')}
              </Button>
            </div>
          </section>
        </div>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}
