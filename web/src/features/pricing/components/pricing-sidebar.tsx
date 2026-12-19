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
  ChevronDown,
  Image,
  Layers,
  LayoutGrid,
  MessageSquareText,
  RotateCcw,
  Sparkles,
  Video,
} from 'lucide-react'
import { memo, useMemo, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Button } from '@/components/ui/button'
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from '@/components/ui/collapsible'
import { SheetTitle } from '@/components/ui/sheet'
import { toIntlLocale } from '@/i18n/languages'
import { formatNumber } from '@/lib/format'
import { getLobeIcon } from '@/lib/lobe-icon'
import { cn } from '@/lib/utils'

import { FILTER_ALL, MODEL_TYPES, type PricingModelType } from '../constants'
import { getModelType, parseTags } from '../lib/filters'
import type { PricingModel, PricingVendor } from '../types'

const GROUP_PREVIEW_LIMIT = 6
const MODEL_TYPE_ICONS = { chat: MessageSquareText, image: Image, video: Video }

export interface PricingSidebarProps {
  vendorFilter: string
  groupFilter: string
  modelTypeFilter: PricingModelType | typeof FILTER_ALL
  tagFilter: string
  onVendorChange: (value: string) => void
  onGroupChange: (value: string) => void
  onModelTypeChange: (value: PricingModelType | typeof FILTER_ALL) => void
  onTagChange: (value: string) => void
  vendors: PricingVendor[]
  groups: string[]
  groupRatios?: Record<string, number>
  models: PricingModel[]
  hasActiveFilters: boolean
  onClearFilters: () => void
  inDrawer?: boolean
  className?: string
}

function formatGroupRatio(ratio: number | undefined): string | undefined {
  if (ratio == null) return undefined
  const formatted = Number.isInteger(ratio)
    ? ratio.toString()
    : ratio.toFixed(3).replace(/0+$/, '').replace(/\.$/, '')
  return `×${formatted}`
}

function FilterSection(props: { title: string; children: ReactNode }) {
  return (
    <Collapsible defaultOpen className='border-b px-1.5 py-2 last:border-b-0'>
      <CollapsibleTrigger className='group text-muted-foreground hover:text-foreground flex w-full items-center justify-between rounded-md px-2.5 py-1.5 text-xs font-semibold'>
        {props.title}
        <ChevronDown
          aria-hidden='true'
          className='size-3.5 -rotate-90 transition-transform group-aria-expanded:rotate-0'
        />
      </CollapsibleTrigger>
      <CollapsibleContent>
        <div role='group' aria-label={props.title} className='space-y-0.5'>
          {props.children}
        </div>
      </CollapsibleContent>
    </Collapsible>
  )
}

function FilterRow(props: {
  label: string
  icon: ReactNode
  detail?: string
  active: boolean
  disabled?: boolean
  onClick: () => void
}) {
  return (
    <Button
      type='button'
      variant='ghost'
      onClick={props.onClick}
      aria-pressed={props.active}
      disabled={props.disabled}
      className={cn(
        'text-foreground/80 h-8 w-full min-w-0 justify-start gap-3 px-3 font-normal',
        props.active &&
          'bg-foreground/6 text-foreground hover:bg-foreground/8 dark:hover:bg-foreground/8 font-semibold'
      )}
      title={props.label}
    >
      <span
        aria-hidden='true'
        className={cn(
          'flex size-4 shrink-0 items-center justify-center',
          props.active && 'text-primary'
        )}
      >
        {props.icon}
      </span>
      <span className='min-w-0 flex-1 truncate text-start'>{props.label}</span>
      {props.detail && (
        <span className='text-muted-foreground shrink-0 text-xs font-normal tabular-nums'>
          {props.detail}
        </span>
      )}
    </Button>
  )
}

export const PricingSidebar = memo(function PricingSidebar(
  props: PricingSidebarProps
) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [showAllGroups, setShowAllGroups] = useState(false)
  const { vendorNames, typeCounts, tags } = useMemo(() => {
    const vendorNames = new Set<string>()
    const typeCounts = { chat: 0, image: 0, video: 0 }
    const tags = new Map<string, { label: string; count: number }>()
    for (const model of props.models) {
      if (model.vendor_name) vendorNames.add(model.vendor_name)
      const type = getModelType(model)
      if (type) typeCounts[type]++
      const seen = new Set<string>()
      for (const label of parseTags(model.tags)) {
        const key = label.toLowerCase()
        if (seen.has(key)) continue
        seen.add(key)
        const tag = tags.get(key)
        if (tag) tag.count++
        else tags.set(key, { label, count: 1 })
      }
    }
    return { vendorNames, typeCounts, tags: [...tags] }
  }, [props.models])

  const groups = useMemo(
    () =>
      [...props.groups].sort(
        (a, b) =>
          (props.groupRatios?.[a] ?? Infinity) -
          (props.groupRatios?.[b] ?? Infinity)
      ),
    [props.groups, props.groupRatios]
  )
  const visibleGroups = showAllGroups
    ? groups
    : groups.slice(0, GROUP_PREVIEW_LIMIT)
  if (
    !showAllGroups &&
    groups.indexOf(props.groupFilter) >= GROUP_PREVIEW_LIMIT
  ) {
    visibleGroups[GROUP_PREVIEW_LIMIT - 1] = props.groupFilter
  }

  return (
    <aside
      className={cn(
        'bg-card min-h-0 overflow-y-auto',
        !props.inDrawer && 'rounded-xl border',
        props.className
      )}
    >
      <div
        className={cn(
          'bg-card sticky top-0 flex items-center justify-between border-b px-4 py-4',
          props.inDrawer && 'pe-12 py-3'
        )}
      >
        {props.inDrawer ? (
          <SheetTitle className='text-sm font-semibold'>
            {t('Filter')}
          </SheetTitle>
        ) : (
          <h2 className='text-sm font-semibold'>{t('Filter')}</h2>
        )}
        <Button
          type='button'
          variant='ghost'
          size='sm'
          onClick={props.onClearFilters}
          disabled={!props.hasActiveFilters}
          className='text-muted-foreground gap-1.5 px-1 text-xs'
        >
          <RotateCcw aria-hidden='true' />
          {t('Reset')}
        </Button>
      </div>

      <FilterSection title={t('Model vendors')}>
        <FilterRow
          label={t('All')}
          icon={<Sparkles />}
          active={props.vendorFilter === FILTER_ALL}
          onClick={() => props.onVendorChange(FILTER_ALL)}
        />
        {props.vendors
          .filter((vendor) => vendorNames.has(vendor.name))
          .map((vendor) => (
            <FilterRow
              key={vendor.id}
              label={vendor.name}
              icon={getLobeIcon(vendor.icon || vendor.name, 16)}
              active={props.vendorFilter === vendor.name}
              onClick={() => props.onVendorChange(vendor.name)}
            />
          ))}
      </FilterSection>

      <FilterSection title={t('Groups')}>
        <FilterRow
          label={t('All groups')}
          icon={<Layers />}
          active={props.groupFilter === FILTER_ALL}
          onClick={() => props.onGroupChange(FILTER_ALL)}
        />
        {visibleGroups.map((group) => (
          <FilterRow
            key={group}
            label={group}
            detail={formatGroupRatio(props.groupRatios?.[group])}
            icon={<Layers />}
            active={props.groupFilter === group}
            onClick={() => props.onGroupChange(group)}
          />
        ))}
        {groups.length > GROUP_PREVIEW_LIMIT && (
          <Button
            type='button'
            variant='ghost'
            className='text-muted-foreground w-full text-xs'
            aria-expanded={showAllGroups}
            onClick={() => setShowAllGroups((expanded) => !expanded)}
          >
            {showAllGroups
              ? t('Show less')
              : t('Show all {{total}} groups', {
                  total: formatNumber(groups.length, locale),
                })}
          </Button>
        )}
      </FilterSection>

      <FilterSection title={t('Type')}>
        <FilterRow
          label={t('All')}
          icon={<LayoutGrid />}
          active={props.modelTypeFilter === FILTER_ALL}
          onClick={() => props.onModelTypeChange(FILTER_ALL)}
        />
        {MODEL_TYPES.map((type) => {
          const Icon = MODEL_TYPE_ICONS[type]
          return (
            <FilterRow
              key={type}
              label={type.toUpperCase()}
              detail={formatNumber(typeCounts[type], locale)}
              icon={<Icon />}
              active={props.modelTypeFilter === type}
              disabled={typeCounts[type] === 0}
              onClick={() => props.onModelTypeChange(type)}
            />
          )
        })}
      </FilterSection>

      <FilterSection title={t('Tags')}>
        <div className='flex flex-wrap gap-1.5 px-1 pb-2'>
          {tags.length === 0 && (
            <span className='text-muted-foreground px-1.5 text-xs'>
              {t('No tags')}
            </span>
          )}
          {tags.map(([key, tag]) => (
            <Button
              key={key}
              type='button'
              variant='secondary'
              size='sm'
              aria-pressed={props.tagFilter === key}
              title={tag.label}
              className='aria-pressed:bg-primary aria-pressed:text-primary-foreground max-w-full rounded-full text-xs font-normal'
              onClick={() =>
                props.onTagChange(props.tagFilter === key ? FILTER_ALL : key)
              }
            >
              <span className='truncate'>{tag.label}</span>
              <span className='tabular-nums opacity-70'>
                {formatNumber(tag.count, locale)}
              </span>
            </Button>
          ))}
        </div>
      </FilterSection>
    </aside>
  )
})
