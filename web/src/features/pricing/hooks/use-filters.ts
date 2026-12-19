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
import { useSearch } from '@tanstack/react-router'
import { useMemo, useCallback, useState } from 'react'

import { useDebounce } from '@/hooks/use-debounce'

import {
  FILTER_ALL,
  SORT_OPTIONS,
  DEFAULT_TOKEN_UNIT,
  VIEW_MODES,
  type PricingModelType,
  type ViewMode,
} from '../constants'
import { filterAndSortModels } from '../lib/filters'
import type { ModelOrder, PricingModel, TokenUnit } from '../types'

export function useFilters(models: PricingModel[], modelOrder?: ModelOrder) {
  const search = useSearch({ from: '/pricing/' })
  const [searchInput, setSearchInput] = useState(search.search ?? '')
  const debouncedSearchInput = useDebounce(searchInput, 200)
  const [sortBy, setSortBy] = useState(search.sort || SORT_OPTIONS.RECOMMENDED)
  const [vendorFilter, setVendorFilter] = useState(search.vendor || FILTER_ALL)
  const [groupFilter, setGroupFilter] = useState(search.group || FILTER_ALL)
  const [modelTypeFilter, setModelTypeFilter] = useState<
    PricingModelType | typeof FILTER_ALL
  >(search.modelType ?? FILTER_ALL)
  const [tagFilter, setTagFilter] = useState(
    search.tag?.toLowerCase() || FILTER_ALL
  )
  const [tokenUnit, setTokenUnit] = useState<TokenUnit>(
    search.tokenUnit === 'K' ? 'K' : DEFAULT_TOKEN_UNIT
  )
  const [viewMode, setViewMode] = useState<ViewMode>(
    search.view === VIEW_MODES.TABLE ? VIEW_MODES.TABLE : VIEW_MODES.CARD
  )
  const [showRechargePrice, setShowRechargePrice] = useState(
    search.rechargePrice === true
  )

  const filteredModels = useMemo(
    () =>
      filterAndSortModels(models, {
        search: debouncedSearchInput,
        vendor: vendorFilter,
        group: groupFilter,
        modelType: modelTypeFilter,
        tag: tagFilter,
        sortBy,
        modelOrder,
      }),
    [
      models,
      modelOrder,
      debouncedSearchInput,
      vendorFilter,
      groupFilter,
      modelTypeFilter,
      tagFilter,
      sortBy,
    ]
  )

  const activeFilterCount = [
    vendorFilter,
    groupFilter,
    modelTypeFilter,
    tagFilter,
  ].filter((value) => value !== FILTER_ALL).length

  const clearFilters = useCallback(() => {
    setVendorFilter(FILTER_ALL)
    setGroupFilter(FILTER_ALL)
    setModelTypeFilter(FILTER_ALL)
    setTagFilter(FILTER_ALL)
  }, [])

  const clearSearch = useCallback(() => setSearchInput(''), [])

  return {
    searchInput,
    sortBy,
    vendorFilter,
    groupFilter,
    modelTypeFilter,
    tagFilter,
    tokenUnit,
    viewMode,
    showRechargePrice,
    setSearchInput,
    setSortBy,
    setVendorFilter,
    setGroupFilter,
    setModelTypeFilter,
    setTagFilter,
    setTokenUnit,
    setViewMode,
    setShowRechargePrice,
    filteredModels,
    hasActiveFilters: activeFilterCount > 0,
    activeFilterCount,
    clearFilters,
    clearSearch,
  }
}
