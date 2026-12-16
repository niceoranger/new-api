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
  return (
    <li className='flex min-w-0 flex-col gap-1.5'>
      <PelicanUpstreamImage check={check} />
      <p
        className='truncate font-mono text-xs'
        title={`${check.model} · ${check.reasoning_effort}`}
      >
        {check.model}
        <span className='text-muted-foreground'>
          {' '}
          · {check.reasoning_effort}
        </span>
      </p>
      <StatusBadge
        type='text'
        showDot
        copyable={false}
        {...upstreamStatus(check, t)}
      />
      <p className='text-muted-foreground text-xs tabular-nums'>
        {checkTime(check.completed_at, locale)}
        {' · '}
        {formatNumber(check.duration_ms / 1000, locale)} s
      </p>
      {check.error && (
        <p className='text-destructive text-xs wrap-anywhere'>{check.error}</p>
      )}
    </li>
  )
}
