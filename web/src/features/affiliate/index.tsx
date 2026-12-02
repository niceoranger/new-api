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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { CopyButton } from '@/components/copy-button'
import { SectionPageLayout } from '@/components/layout'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Skeleton } from '@/components/ui/skeleton'
import { getAffCode } from '@/features/affiliate/api'
import { getUserProfile } from '@/features/profile/api'
import { transferAffiliateQuota } from '@/features/wallet/api'
import { formatNumber, formatQuota } from '@/lib/format'
import { handleServerError } from '@/lib/handle-server-error'

export function Affiliate() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [amount, setAmount] = useState('')

  const profileQuery = useQuery({
    queryKey: ['affiliate', 'profile'],
    queryFn: getUserProfile,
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
    mutationFn: (quota: number) => transferAffiliateQuota({ quota }),
    onSuccess: () => {
      toast.success(t('affiliate.transferred'))
      setAmount('')
      queryClient.invalidateQueries({ queryKey: ['affiliate'] })
      queryClient.invalidateQueries({ queryKey: ['user-profile'] })
    },
    onError: (error) => handleServerError(error),
  })

  const transferableQuota = profile?.aff_quota ?? 0
  const parsedAmount = Math.floor(Number(amount) || 0)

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
                value: formatNumber(profile?.aff_count ?? 0),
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
            {inviteLink ? (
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
            ) : (
              <Skeleton className='mt-3 h-10 w-full' />
            )}
          </section>

          <section className='bg-card border-border rounded-xl border p-5'>
            <h2 className='text-foreground text-sm font-semibold'>
              {t('affiliate.transferTitle')}
            </h2>
            <p className='text-muted-foreground mt-1 text-xs'>
              {t('affiliate.transferDesc')}
            </p>
            <div className='mt-3 flex flex-wrap items-center gap-2'>
              <Input
                value={amount}
                onChange={(event) => setAmount(event.target.value)}
                inputMode='numeric'
                placeholder={t('affiliate.amountPlaceholder')}
                aria-label={t('affiliate.transferTitle')}
                className='w-48'
              />
              <Button
                disabled={
                  transferMutation.isPending ||
                  parsedAmount <= 0 ||
                  parsedAmount > transferableQuota
                }
                onClick={() => transferMutation.mutate(parsedAmount)}
              >
                {t('affiliate.transferAction')}
                <ArrowRight className='size-4' aria-hidden='true' />
              </Button>
              <Button
                variant='ghost'
                size='sm'
                onClick={() => setAmount(String(transferableQuota))}
                disabled={transferableQuota <= 0}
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
