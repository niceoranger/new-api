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
import { Check, Moon, Palette, SlidersHorizontal, Sun } from 'lucide-react'
import { useEffect } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuSub,
  DropdownMenuSubContent,
  DropdownMenuSubTrigger,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { useThemeCustomization } from '@/context/theme-customization-provider'
import { useTheme } from '@/context/theme-provider'
import { THEME_PRESETS } from '@/lib/theme-customization'
import { cn } from '@/lib/utils'

function getPresetDotBackground(
  preset: (typeof THEME_PRESETS)[number]
): string {
  if (preset.value === 'clear-blue') {
    return 'linear-gradient(135deg, #2563eb 0%, #38bdf8 60%, #22d3ee 100%)'
  }
  return `linear-gradient(135deg, ${preset.swatches[0]} 0%, ${preset.swatches[1] ?? preset.swatches[0]} 100%)`
}

type ThemeSwitchProps = {
  /**
   * Adds a last menu entry that opens the appearance settings, where the
   * presets of this menu are tuned further.
   */
  onOpenAppearanceSettings?: () => void
}

export function ThemeSwitch(props: ThemeSwitchProps = {}) {
  const { t } = useTranslation()
  const { theme, setTheme } = useTheme()
  const { customization, setPreset } = useThemeCustomization()

  /* Update theme-color meta tag
   * when theme is updated */
  useEffect(() => {
    const themeColor = theme === 'dark' ? '#020817' : '#fff'
    const metaThemeColor = document.querySelector("meta[name='theme-color']")
    if (metaThemeColor) metaThemeColor.setAttribute('content', themeColor)
  }, [theme])

  return (
    <DropdownMenu modal={false}>
      <DropdownMenuTrigger
        render={<Button variant='ghost' size='icon' className='h-9 w-9' />}
      >
        <Sun className='size-[1.2rem] scale-100 rotate-0 transition-all dark:scale-0 dark:-rotate-90' />
        <Moon className='absolute size-[1.2rem] scale-0 rotate-90 transition-all dark:scale-100 dark:rotate-0' />
        <span className='sr-only'>{t('Toggle theme')}</span>
      </DropdownMenuTrigger>
      <DropdownMenuContent align='end'>
        <DropdownMenuItem onClick={() => setTheme('light')}>
          {t('Light')}{' '}
          <Check
            size={14}
            className={cn('ms-auto', theme !== 'light' && 'hidden')}
          />
        </DropdownMenuItem>
        <DropdownMenuItem onClick={() => setTheme('dark')}>
          {t('Dark')}
          <Check
            size={14}
            className={cn('ms-auto', theme !== 'dark' && 'hidden')}
          />
        </DropdownMenuItem>
        <DropdownMenuItem onClick={() => setTheme('system')}>
          {t('System')}
          <Check
            size={14}
            className={cn('ms-auto', theme !== 'system' && 'hidden')}
          />
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuSub>
          <DropdownMenuSubTrigger>
            <Palette className='size-3.5 opacity-75' aria-hidden='true' />
            <span>{t('Color preset')}</span>
          </DropdownMenuSubTrigger>
          <DropdownMenuSubContent className='min-w-44'>
            {THEME_PRESETS.map((preset) => (
              <DropdownMenuItem
                key={preset.value}
                onClick={() => setPreset(preset.value)}
              >
                <span
                  aria-hidden='true'
                  className='ring-border/60 size-3 shrink-0 rounded-full ring-1'
                  style={{ background: getPresetDotBackground(preset) }}
                />
                <span className='truncate'>{t(`preset.${preset.value}`)}</span>
                <Check
                  size={14}
                  className={cn(
                    'ms-auto',
                    customization.preset !== preset.value && 'hidden'
                  )}
                />
              </DropdownMenuItem>
            ))}
          </DropdownMenuSubContent>
        </DropdownMenuSub>
        {props.onOpenAppearanceSettings && (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={props.onOpenAppearanceSettings}>
              <SlidersHorizontal
                className='size-3.5 opacity-75'
                aria-hidden='true'
              />
              <span>{t('Theme Settings')}</span>
            </DropdownMenuItem>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
