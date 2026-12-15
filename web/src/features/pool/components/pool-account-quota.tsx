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
import { useTranslation } from 'react-i18next'

import { Progress } from '@/components/ui/progress'
import { toIntlLocale } from '@/i18n/languages'
import { resolveLocalizedText } from '@/lib/localized-text'

import { formatPoolTime, windowUsedPercent } from '../lib/pool-accounts'
import type { PoolAccount } from '../types'

type PoolAccountQuotaProps = {
  account: PoolAccount
}

export function PoolAccountQuota(props: PoolAccountQuotaProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const account = props.account

  if (account.windows.length === 0) {
    const label = account.unlimited ? t('Unlimited') : t('Not synced')
    return (
      <span
        className='text-muted-foreground text-xs'
        title={account.balanceError}
      >
        {label}
      </span>
    )
  }

  return (
    <div className='flex min-w-44 flex-col gap-2'>
      {account.windows.map((window) => {
        const name =
          resolveLocalizedText(window.name, locale ?? 'en') || t('Window')
        const percent = windowUsedPercent(window)
        const resetAt = formatPoolTime(window.resetAt, locale)
        return (
          <div
            key={`${name}:${String(window.resetAt ?? '')}`}
            className='flex flex-col gap-1'
          >
            <div className='flex items-center justify-between gap-2 text-xs'>
              <span className='truncate'>{name}</span>
              <span className='text-muted-foreground shrink-0 tabular-nums'>
                {t('{{percent}}% used', { percent })}
              </span>
            </div>
            <Progress value={percent} aria-label={name} />
            {resetAt && (
              <span className='text-muted-foreground text-xs'>
                {t('Resets at {{time}}', { time: resetAt })}
              </span>
            )}
          </div>
        )
      })}
      {account.balanceError && (
        <span className='text-destructive text-xs break-words'>
          {account.balanceError}
        </span>
      )}
    </div>
  )
}
