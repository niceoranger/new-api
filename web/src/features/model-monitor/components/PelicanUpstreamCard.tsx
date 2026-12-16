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
import {
  ArrowLeft01Icon,
  ArrowRight01Icon,
  Tick02Icon,
} from '@hugeicons/core-free-icons'
import { HugeiconsIcon } from '@hugeicons/react'
import { useId, useRef, useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader } from '@/components/ui/card'
import { ScrollArea } from '@/components/ui/scroll-area'
import { ToggleGroup, ToggleGroupItem } from '@/components/ui/toggle-group'
import { useMediaQuery } from '@/hooks/use-media-query'

import type { UpstreamMonitor } from '../api'
import { upstreamMonitorStatus } from '../lib/pelican-result'
import { PelicanUpstreamGallery } from './PelicanUpstreamGallery'

export function PelicanUpstreamCard(props: { monitor: UpstreamMonitor }) {
  const { t } = useTranslation()
  const monitor = props.monitor
  const models = monitor.models.map((check) => check.model)
  const [selected, setSelected] = useState('')
  const model = models.includes(selected) ? selected : ''
  const viewport = useRef<HTMLDivElement>(null)
  const galleryId = useId()
  // ToggleGroup reserves the empty string for a generated item ID.
  const allModels = useId()
  const reduceMotion = useMediaQuery('(prefers-reduced-motion: reduce)')

  function scrollPage(direction: -1 | 1) {
    const area = viewport.current
    if (!area) return
    area.scrollBy({
      left: direction * area.clientWidth,
      behavior: reduceMotion ? 'instant' : 'smooth',
    })
  }

  const filters = (
    <ToggleGroup
      aria-label={t('Model')}
      orientation='vertical'
      spacing={1}
      className='grid w-full min-w-0 grid-cols-1'
      value={[model || allModels]}
      onValueChange={([value]) => {
        if (typeof value === 'string') {
          setSelected(value === allModels ? '' : value)
        }
      }}
    >
      {['', ...models].map((name) => (
        <ToggleGroupItem
          key={name}
          value={name || allModels}
          aria-controls={galleryId}
          className='text-muted-foreground aria-pressed:bg-primary/20 aria-pressed:text-foreground h-auto min-h-8 min-w-0 justify-between rounded-sm py-1 text-start whitespace-normal aria-pressed:font-semibold'
        >
          <span className='min-w-0 wrap-anywhere'>{name || t('All')}</span>
          {model === name && <HugeiconsIcon icon={Tick02Icon} aria-hidden />}
        </ToggleGroupItem>
      ))}
    </ToggleGroup>
  )

  return (
    <Card
      role='listitem'
      aria-label={`${monitor.group} · ${t('Upstream checks')}`}
      className='@container/monitor min-w-0 rounded-none ring-0'
    >
      <ScrollArea
        orientation='horizontal'
        className='grid min-w-0 items-center gap-y-3 @xl/monitor:grid-cols-[13rem_minmax(0,1fr)] @5xl/monitor:grid-cols-[15rem_minmax(0,1fr)]'
        viewportProps={{
          id: galleryId,
          ref: viewport,
          role: 'region',
          'aria-label': `${monitor.group} · ${t('Recent checks')}`,
          className: 'overscroll-x-contain rounded-sm',
        }}
        render={(root, state) => (
          <div {...root}>
            <CardHeader className='min-w-0 gap-3 @xl/monitor:pr-0'>
              <div className='flex min-w-0 flex-col gap-1'>
                <h3 className='font-semibold wrap-anywhere'>{monitor.group}</h3>
                <p className='text-muted-foreground text-xs tabular-nums'>
                  {t('{{count}} records', { count: monitor.total })} ·{' '}
                  {monitor.mode}
                </p>
                <StatusBadge
                  type='text'
                  showDot
                  copyable={false}
                  className='text-xs'
                  {...upstreamMonitorStatus(monitor, t)}
                />
              </div>
              {filters}
              <div className='flex gap-1.5'>
                <Button
                  variant='outline'
                  size='icon'
                  className='rounded-sm'
                  aria-label={t('Previous page')}
                  aria-controls={galleryId}
                  disabled={!state.overflowXStart}
                  onClick={() => scrollPage(-1)}
                >
                  <HugeiconsIcon icon={ArrowLeft01Icon} aria-hidden />
                </Button>
                <Button
                  variant='outline'
                  size='icon'
                  className='rounded-sm'
                  aria-label={t('Next page')}
                  aria-controls={galleryId}
                  disabled={!state.overflowXEnd}
                  onClick={() => scrollPage(1)}
                >
                  <HugeiconsIcon icon={ArrowRight01Icon} aria-hidden />
                </Button>
              </div>
            </CardHeader>
            <CardContent className='min-w-0'>
              {/* Remount only the scrollable strip when the filter changes. */}
              <div key={model} className='relative min-w-0'>
                {root.children}
              </div>
            </CardContent>
          </div>
        )}
      >
        <PelicanUpstreamGallery monitor={monitor.id} model={model} />
      </ScrollArea>
    </Card>
  )
}
