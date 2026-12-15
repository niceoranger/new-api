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
import { useQuery } from '@tanstack/react-query'
import { Check, Minus } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { StaticDataTable } from '@/components/data-table'
import { Dialog } from '@/components/dialog'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { StatusBadge } from '@/components/status-badge'
import { Label } from '@/components/ui/label'
import { NativeSelect, NativeSelectOption } from '@/components/ui/native-select'
import { Switch } from '@/components/ui/switch'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'

import { getPelican, type PelicanRow } from '../api'
import {
  checkStatus,
  checkTime,
  hasCurrentScore,
  latency,
  targetKey,
} from '../lib/pelican-result'
import { PelicanCard } from './PelicanCard'

function Drawing(props: { userId: number; row: PelicanRow; artId: string }) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const { group, model, mode, art_at, checked_at } = props.row
  const previous =
    !hasCurrentScore(props.row) || !art_at || art_at !== checked_at
  const [broken, setBroken] = useState(false)
  const image = useQuery({
    queryKey: ['pelican-art', props.userId, group, model, mode, props.artId],
    queryFn: async ({ signal }) => {
      const data = await getPelican<{ svg: string }>(
        `/art/${encodeURIComponent(props.artId)}`,
        signal,
        { group, model, mode }
      )
      // Keep model output in an image context, including when the SVG is animated.
      return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(data.svg)}`
    },
    gcTime: 0,
    staleTime: Infinity,
    retry: false,
    meta: { errorToast: false },
  })
  if (image.isPending) return <LoadingState className='min-h-32' />
  if (image.isError || broken) {
    return (
      <ErrorState
        className='min-h-32'
        title={t('Failed to load image')}
        onRetry={() => {
          setBroken(false)
          void image.refetch()
        }}
      />
    )
  }
  const label = previous ? t('Previous drawing') : t('Last successful check')
  return (
    <figure className='flex flex-col gap-1'>
      <figcaption
        className={cn('text-xs font-medium', previous && 'text-warning')}
      >
        {label} · {checkTime(art_at, locale)}
      </figcaption>
      <img
        src={image.data}
        alt={`${label} · ${model} · ${group} · ${mode}`}
        draggable={false}
        className='aspect-video max-h-80 w-full rounded-lg border bg-white object-contain'
        onError={() => setBroken(true)}
      />
    </figure>
  )
}

export function PelicanComparison(props: {
  userId: number
  primary: PelicanRow
  rows: PelicanRow[]
  onClose: () => void
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [preview, setPreview] = useState(false)
  const [other, setOther] = useState('')
  const options = props.rows.filter((row) => row !== props.primary)
  const secondary = options.find((row) => targetKey(row) === other)
  const rows = secondary ? [props.primary, secondary] : [props.primary]
  const checks = {
    canvas: t('Canvas'),
    wheels: t('Wheels'),
    rotation: t('Rotation'),
    pedals: t('Pedals'),
    pelican: t('Pelican'),
    loop: t('Loop'),
  }

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) props.onClose()
      }}
      title={t('Compare checks')}
      description={
        <>
          {t(
            'A drop means at least 2 points below the median of the previous 3–5 comparable checks.'
          )}{' '}
          {t('Two consecutive drops')} → {t('Possible quality drop')}
        </>
      }
      contentClassName={secondary ? 'sm:max-w-6xl' : 'sm:max-w-2xl'}
      bodyClassName='flex flex-col gap-3'
    >
      <div className='flex flex-wrap items-center justify-between gap-3'>
        {options.length > 0 && (
          <div className='flex min-w-0 flex-1 basis-64 flex-wrap items-center gap-2'>
            <Label htmlFor='pelican-compare'>{t('Compare with')}</Label>
            <NativeSelect
              className='min-w-0 flex-1 basis-40'
              id='pelican-compare'
              value={secondary ? other : ''}
              onChange={(event) => setOther(event.target.value)}
            >
              <NativeSelectOption value=''>
                {t('Select model')}
              </NativeSelectOption>
              {options.map((row) => (
                <NativeSelectOption key={targetKey(row)} value={targetKey(row)}>
                  {row.model} · {row.group} · {row.mode}
                </NativeSelectOption>
              ))}
            </NativeSelect>
          </div>
        )}
        <div className='flex items-center gap-2'>
          <Switch
            id='pelican-preview'
            checked={preview}
            onCheckedChange={setPreview}
            disabled={!rows.some((row) => row.art_id)}
          />
          <Label htmlFor='pelican-preview'>{t('Show preview')}</Label>
        </div>
      </div>
      <div className={cn('grid min-w-0 gap-3', secondary && 'md:grid-cols-2')}>
        {rows.map((row) => (
          <PelicanCard key={targetKey(row)} row={row}>
            {preview && row.art_id && (
              <Drawing
                key={row.art_id}
                row={row}
                artId={row.art_id}
                userId={props.userId}
              />
            )}
            {!row.art_id && (
              <p className='text-muted-foreground text-xs'>
                {t('Preview unavailable')}
              </p>
            )}
            {hasCurrentScore(row) && (row.checks || row.score === 0) && (
              <ul className='grid grid-cols-2 gap-1 text-xs sm:grid-cols-3'>
                {Object.entries(checks).map(([key, label]) => {
                  const passed = row.checks?.includes(key)
                  const Icon = passed ? Check : Minus
                  return (
                    <li key={key} className='flex items-center gap-1'>
                      <Icon
                        className={cn(
                          'size-3.5',
                          passed ? 'text-success' : 'text-muted-foreground'
                        )}
                        aria-hidden='true'
                      />
                      {label}
                      <span className='sr-only'>
                        {passed ? t('Passed') : t('Failed')}
                      </span>
                    </li>
                  )
                })}
              </ul>
            )}
            <h4 className='mt-1 font-medium'>{t('Recent checks')}</h4>
            <StaticDataTable
              data={row.history ?? []}
              tableProps={{
                'aria-label': `${t('Recent checks')} · ${row.model} · ${row.group} · ${row.mode}`,
              }}
              tableClassName='text-xs tabular-nums'
              emptyContent={t('No history data available')}
              columns={[
                {
                  id: 'time',
                  header: t('Time'),
                  cell: (sample) => (
                    <span className='whitespace-normal'>
                      {checkTime(sample.checked_at, locale)}
                    </span>
                  ),
                },
                {
                  id: 'status',
                  header: t('Status'),
                  cell: (sample) => (
                    <StatusBadge
                      type='text'
                      className='text-xs'
                      copyable={false}
                      {...checkStatus(sample, t)}
                    />
                  ),
                },
                {
                  id: 'score',
                  header: t('Score'),
                  cell: (sample) =>
                    sample.status === 'complete' && sample.score != null
                      ? `${formatNumber(sample.score, locale)} / 6`
                      : '—',
                },
                {
                  id: 'latency',
                  header: t('Latency'),
                  cell: (sample) => latency(sample, locale),
                },
              ]}
            />
          </PelicanCard>
        ))}
      </div>
    </Dialog>
  )
}
