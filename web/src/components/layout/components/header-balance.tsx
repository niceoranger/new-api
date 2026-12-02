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
import { Link } from '@tanstack/react-router'
import { Wallet } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import { useIsSidebarModuleVisible } from '@/hooks/use-sidebar-config'
import { formatQuota } from '@/lib/format'
import { useAuthStore } from '@/stores/auth-store'

/**
 * Balance pill and recharge shortcut in the console header. Hidden when the
 * wallet module is turned off, since both targets live under `/wallet`.
 */
export function HeaderBalance() {
  const { t } = useTranslation()
  const quota = useAuthStore((state) => state.auth.user?.quota)
  const walletVisible = useIsSidebarModuleVisible('/wallet')

  if (!walletVisible) return null

  return (
    <div className='hidden items-center gap-1.5 sm:flex'>
      <Link
        to='/wallet'
        aria-label={t('Balance')}
        className='border-border bg-card text-foreground hover:bg-muted inline-flex h-8 items-center gap-1.5 rounded-lg border px-2.5 text-sm font-medium tabular-nums transition-colors'
      >
        <Wallet className='text-muted-foreground size-4' aria-hidden='true' />
        {formatQuota(Number(quota ?? 0))}
      </Link>
      <Button render={<Link to='/wallet' />}>{t('Recharge')}</Button>
    </div>
  )
}
