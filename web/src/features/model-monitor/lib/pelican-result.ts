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
import type { TFunction } from 'i18next'

import type { StatusVariant } from '@/components/status-badge'
import { formatNumber } from '@/lib/format'

import type { PelicanRow, Sample, UpstreamCheck, UpstreamMonitor } from '../api'

export function targetKey(row: PelicanRow): string {
  return JSON.stringify([row.group, row.model, row.mode])
}

export function checkTime(
  seconds: number | undefined,
  locale?: string
): string {
  return seconds && seconds > 0
    ? new Date(seconds * 1000).toLocaleString(locale)
    : '—'
}

export function latency(sample: Sample, locale?: string): string {
  if (sample.status === 'queued' || sample.status === 'running') return '—'
  return `${formatNumber(sample.latency_ms, locale)} ms`
}

export function hasCurrentScore(row: PelicanRow): boolean {
  return row.status === 'complete' && !row.stale && row.score != null
}

type CheckStatus = { label: string; variant: StatusVariant }

export function checkStatus(
  sample: Sample | PelicanRow,
  t: TFunction
): CheckStatus {
  if (sample.status !== 'complete') {
    const labels = {
      queued: t('Queued'),
      running: t('Running'),
      failed: t('Failed'),
      timeout: t('Task timed out'),
      incomplete: t('Incomplete'),
      cancelled: t('Cancelled'),
      unsafe: t('Unsafe SVG'),
      too_large: t('Response too large'),
    }
    let variant: StatusVariant = 'danger'
    if (sample.status === 'queued' || sample.status === 'running') {
      variant = 'info'
    }
    if (sample.status === 'cancelled') variant = 'neutral'
    const label = labels[sample.status]
    return {
      label:
        'stale' in sample && sample.stale ? `${label} · ${t('Stale')}` : label,
      variant,
    }
  }
  if (!('stale' in sample)) return { label: t('Completed'), variant: 'neutral' }
  if (sample.stale) return { label: t('Stale'), variant: 'neutral' }
  if (sample.score != null) {
    switch (sample.verdict) {
      case 'baseline':
        return { label: t('Building baseline'), variant: 'info' }
      case 'stable':
        return { label: t('Stable'), variant: 'success' }
      case 'watch':
        return { label: t('One lower score'), variant: 'warning' }
      case 'suspect':
        return { label: t('Possible quality drop'), variant: 'danger' }
    }
  }
  return { label: t('Unknown'), variant: 'neutral' }
}

// The upstream reports a check in two steps: whether the drawing was
// generated, and whether it still equals the checksum recorded for the model.
// The tones follow the upstream's own page, and a value it has not decided is
// shown as undecided rather than as healthy or changed.
export function upstreamStatus(
  check: UpstreamCheck,
  t: TFunction
): CheckStatus {
  if (check.generation_status === 'failed') {
    return {
      label: t('Insufficient quota, generation failed.'),
      variant: 'danger',
    }
  }
  if (check.generation_status === 'running') {
    return { label: t('Running'), variant: 'info' }
  }
  if (check.generation_status !== 'success') {
    return { label: t('Unknown'), variant: 'neutral' }
  }
  if (check.checksum_status === 'matched') {
    return { label: t('Matches baseline'), variant: 'success' }
  }
  if (check.checksum_status === 'mismatched') {
    return { label: t('Differs from baseline'), variant: 'warning' }
  }
  return { label: t('Pending'), variant: 'neutral' }
}

// A group speaks for its weakest model, and only counts as healthy once every
// model has been compared.
export function upstreamMonitorStatus(
  monitor: UpstreamMonitor,
  t: TFunction
): CheckStatus {
  if (!monitor.enabled) return { label: t('Paused'), variant: 'neutral' }
  const states = monitor.models.map((check) => upstreamStatus(check, t))
  const alert = states.find(
    (state) => state.variant === 'danger' || state.variant === 'warning'
  )
  if (alert) return alert
  if (!states.length) {
    return { label: t('No data available'), variant: 'neutral' }
  }
  const undecided = states.find((state) => state.variant !== 'success')
  return undecided ?? states[0]
}
