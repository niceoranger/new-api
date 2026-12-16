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
import { Clock01Icon } from '@hugeicons/core-free-icons'
import { HugeiconsIcon } from '@hugeicons/react'
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'

import type { UpstreamCheck } from '../api'
import { checkTime, upstreamStatus } from '../lib/pelican-result'
import { PelicanUpstreamImage } from './PelicanUpstreamImage'

// One record of the upstream: its drawing, what was checked and how it went.
export function PelicanUpstreamTile(props: { check: UpstreamCheck }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const check = props.check
  const status = upstreamStatus(check, t)
  return (
    <li className='bg-card flex min-w-0 shrink-0 flex-col overflow-hidden rounded-sm border'>
      <PelicanUpstreamImage check={check} />
      <div className='flex flex-1 flex-col items-start gap-2 p-3'>
        <p
          className='flex w-full min-w-0 items-baseline justify-between gap-2'
          title={`${check.model} · ${check.reasoning_effort}`}
        >
          <span className='min-w-0 truncate font-semibold'>{check.model}</span>
          <span className='text-muted-foreground text-xs'>
            {check.reasoning_effort}
          </span>
        </p>
        <StatusBadge
          copyable={false}
          className='h-auto rounded-sm bg-current/10 px-2 py-0.5 text-xs'
          {...status}
        />
        {check.error && check.generation_status !== 'failed' && (
          <p
            className='text-destructive text-xs wrap-anywhere'
            title={check.error}
          >
            {t('Insufficient quota, generation failed.')}
          </p>
        )}
        <p className='text-muted-foreground mt-auto flex w-full flex-wrap items-center justify-between gap-1 border-t pt-2 text-xs tabular-nums'>
          <span>{checkTime(check.completed_at, locale)}</span>
          <span className='inline-flex items-center gap-1 whitespace-nowrap'>
            <HugeiconsIcon
              icon={Clock01Icon}
              className='size-3.5'
              aria-hidden
            />
            {formatNumber(check.duration_ms / 1000, locale)} s
          </span>
        </p>
      </div>
    </li>
  )
}
