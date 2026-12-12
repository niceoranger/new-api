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
import { Check, ChevronDown, Languages } from 'lucide-react'
import { useCallback } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import {
  INTERFACE_LANGUAGE_OPTIONS,
  normalizeInterfaceLanguage,
} from '@/i18n/languages'
import { api } from '@/lib/api'
import { cn } from '@/lib/utils'
import { useAuthStore } from '@/stores/auth-store'

type LanguageSwitcherProps = {
  /**
   * What the trigger shows: the languages icon, or the flag and short code
   * of the current language (the icon on phones, where space is short).
   * @default 'icon'
   */
  variant?: 'icon' | 'code'
}

export function LanguageSwitcher(props: LanguageSwitcherProps = {}) {
  const { i18n, t } = useTranslation()
  const user = useAuthStore((s) => s.auth.user)
  const currentLanguageCode = normalizeInterfaceLanguage(i18n.language)
  const currentLanguage =
    INTERFACE_LANGUAGE_OPTIONS.find(
      (lang) => lang.code === currentLanguageCode
    ) ?? INTERFACE_LANGUAGE_OPTIONS[1]
  const handleChangeLanguage = useCallback(
    async (code: string) => {
      await i18n.changeLanguage(code)
      if (user) {
        try {
          await api.put('/api/user/self', { language: code })
        } catch {
          // Best-effort persistence; don't block the UI on failure
        }
      }
    },
    [i18n, user]
  )
  const showsCode = props.variant === 'code'

  return (
    <DropdownMenu modal={false}>
      <DropdownMenuTrigger
        render={
          <Button
            variant='ghost'
            size={showsCode ? 'default' : 'icon'}
            className={showsCode ? 'h-9 w-auto gap-1.5 px-2' : 'h-9 w-9'}
          />
        }
      >
        {showsCode ? (
          <>
            <span
              aria-hidden='true'
              className='hidden text-base leading-none sm:inline'
            >
              {currentLanguage.flag}
            </span>
            <span className='hidden text-sm font-medium sm:inline'>
              {currentLanguage.shortLabel}
            </span>
            <ChevronDown
              aria-hidden='true'
              className='text-muted-foreground hidden size-3.5 sm:inline'
            />
            <Languages aria-hidden='true' className='size-[1.2rem] sm:hidden' />
          </>
        ) : (
          <Languages className='size-[1.2rem]' />
        )}
        <span className='sr-only'>{t('Change language')}</span>
      </DropdownMenuTrigger>
      <DropdownMenuContent align='end'>
        {INTERFACE_LANGUAGE_OPTIONS.map((lang) => (
          <DropdownMenuItem
            key={lang.code}
            onClick={() => handleChangeLanguage(lang.code)}
          >
            {lang.label}
            <Check
              size={14}
              className={cn(
                'ms-auto',
                currentLanguage.code !== lang.code && 'hidden'
              )}
            />
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
