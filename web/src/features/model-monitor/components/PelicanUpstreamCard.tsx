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
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import { Card, CardContent, CardHeader } from '@/components/ui/card'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'

import type { UpstreamMonitor } from '../api'
import { upstreamMonitorStatus } from '../lib/pelican-result'
import { PelicanUpstreamGallery } from './PelicanUpstreamGallery'

// One group of the upstream: how its models are doing right now, and the
// gallery of every record it kept, arranged like the upstream's own page.
export function PelicanUpstreamCard(props: { monitor: UpstreamMonitor }) {
  const { t } = useTranslation()
  const monitor = props.monitor
  const [model, setModel] = useState('')
  return (
    <Card
      size='sm'
      role='listitem'
      aria-label={`${monitor.group} · ${t('Upstream checks')}`}
      className='min-w-0'
    >
      <CardHeader>
        <div className='flex flex-wrap items-center justify-between gap-1'>
          <h3 className='font-semibold wrap-anywhere'>{monitor.group}</h3>
          <StatusBadge
            type='text'
            showDot
            copyable={false}
            {...upstreamMonitorStatus(monitor, t)}
          />
        </div>
        <div className='text-muted-foreground flex flex-wrap items-center gap-x-2 gap-y-1 text-xs'>
          <p>{monitor.mode}</p>
          <p className='tabular-nums'>
            {t('{{count}} records', { count: monitor.total })}
          </p>
        </div>
      </CardHeader>
      <CardContent className='flex min-w-0 flex-col gap-3'>
        {monitor.models.length > 1 && (
          <NativeSelect
            aria-label={t('Model')}
            className='w-60 max-w-full'
            value={model}
            onChange={(event) => setModel(event.target.value)}
          >
            <NativeSelectOption value=''>{t('All')}</NativeSelectOption>
            {monitor.models.map((check) => (
              <NativeSelectOption key={check.model} value={check.model}>
                {check.model}
              </NativeSelectOption>
            ))}
          </NativeSelect>
        )}
        {/* A new filter starts a new gallery, which reads its first pages afresh. */}
        <PelicanUpstreamGallery
          key={`${monitor.id}/${model}`}
          monitor={monitor.id}
          model={model}
        />
      </CardContent>
    </Card>
  )
}
