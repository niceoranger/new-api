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
import { Archive, ArchiveRestore, ArrowDown, ArrowUp, Info } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { QuotaDetailsPopover } from '@/components/quota-details-popover'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber, formatTokenVolume } from '@/lib/format'

import type { UsageLog } from '../data/schema'
import type { LogOtherData } from '../types'

function tokenCount(value?: number): number {
  return value != null && Number.isSafeInteger(value) && value > 0 ? value : 0
}

// Match the dashboard summary: Anthropic reports cache outside the prompt;
// inclusive prompts can have overlapping reads and writes.
function tokenBreakdown(log: UsageLog, other: LogOtherData | null) {
  const read = tokenCount(other?.cache_tokens)
  const splitWrites =
    tokenCount(other?.cache_creation_tokens_5m) +
    tokenCount(other?.cache_creation_tokens_1h)
  const write =
    tokenCount(other?.cache_write_tokens) ||
    splitWrites ||
    tokenCount(other?.cache_creation_tokens) ||
    tokenCount(other?.cache_creation_tokens_12h)
  const prompt = tokenCount(log.prompt_tokens)
  const total =
    tokenCount(other?.input_tokens_total) ||
    (other?.usage_semantic === 'anthropic' ? prompt + read + write : prompt)
  const cached = Math.min(total, read + write)
  const hitRate =
    total > 0 && read <= total
      ? `${((read / total) * 100).toFixed(1)}%`
      : '—'
  return {
    input: total - cached,
    output: tokenCount(log.completion_tokens),
    total,
    read,
    write,
    hitRate,
  }
}

export function DashboardTokenCell(props: {
  log: UsageLog
  other: LogOtherData | null
}) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const { input, output, total, read, write, hitRate } = tokenBreakdown(
    props.log,
    props.other
  )
  if (!total && !output && !read && !write) {
    return <span className='text-muted-foreground'>—</span>
  }

  const inputText = formatNumber(input, locale)
  const outputText = formatNumber(output, locale)
  const details = [
    { label: t('Uncached input'), value: inputText },
    { label: t('Output'), value: outputText },
    { label: t('Cache Read'), value: formatNumber(read, locale) },
    { label: t('Cache Write'), value: formatNumber(write, locale) },
    { label: t('Total input'), value: formatNumber(total, locale) },
    { label: t('Hit Rate'), value: hitRate },
  ]
  return (
    <QuotaDetailsPopover
      title={t('Token Breakdown')}
      triggerLabel={`${t('Token Breakdown')}: ${t('Uncached input')} ${inputText}, ${t('Output')} ${outputText}`}
      details={details}
      description={
        read + write > total && read <= total
          ? t(
              'Overlapping cache reads and writes are counted only once in the total.'
            )
          : undefined
      }
      className='w-fit max-w-full sm:min-w-max'
      triggerClassName='group/tokens gap-2 tabular-nums'
    >
      <span className='flex min-w-0 flex-col gap-1 leading-5'>
        <span className='flex flex-wrap items-center gap-x-3 gap-y-1 font-medium'>
          <span
            className='inline-flex items-center gap-1'
            title={t('Uncached input')}
          >
            <ArrowDown
              aria-hidden
              className='size-4 text-emerald-700 dark:text-emerald-400'
            />
            {inputText}
          </span>
          <span className='inline-flex items-center gap-1' title={t('Output')}>
            <ArrowUp
              aria-hidden
              className='size-4 text-violet-600 dark:text-violet-400'
            />
            {outputText}
          </span>
        </span>
        {(read > 0 || write > 0) && (
          <span className='flex flex-wrap items-center gap-x-2 gap-y-1 !text-xs text-sky-700 dark:text-sky-300'>
            {read > 0 && (
              <span
                className='inline-flex items-center gap-1'
                title={t('Cache Read')}
              >
                <Archive aria-hidden className='size-3.5' />
                {formatTokenVolume(read)}
              </span>
            )}
            {write > 0 && (
              <span
                className='inline-flex items-center gap-1'
                title={t('Cache Write')}
              >
                <ArchiveRestore aria-hidden className='size-3.5' />
                {formatTokenVolume(write)}
              </span>
            )}
            {read > 0 && hitRate !== '—' && (
              <span
                className='inline-flex items-center gap-1 text-emerald-700 dark:text-emerald-400'
                title={t('Hit Rate')}
              >
                <span className='text-muted-foreground' aria-hidden>
                  H
                </span>
                <span>{hitRate}</span>
              </span>
            )}
          </span>
        )}
      </span>
      <Info
        aria-hidden
        className='text-muted-foreground/70 group-hover/tokens:text-foreground size-3.5'
      />
    </QuotaDetailsPopover>
  )
}
