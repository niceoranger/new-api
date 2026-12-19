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
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { CheckSquare, RefreshCcw } from 'lucide-react'
import { useCallback, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { EmptyState } from '@/components/empty-state'
import { ErrorState } from '@/components/error-state'
import { LoadingState } from '@/components/loading-state'
import { Button } from '@/components/ui/button'
import {
  buildPricingChanges,
  getModelPricing,
  invalidateModelPricing,
  saveModelPricing,
  type ModelPricingChange,
} from '@/features/model-pricing/api'
import { applyPriceSyncSelections } from '@/features/model-pricing/pricing'
import { OfficialVendorDocuments } from '@/features/models/components/official-vendor-documents'
import { handleServerError } from '@/lib/handle-server-error'
import {
  createServerError,
  requireServerSuccess,
} from '@/lib/server-error-message'

import { fetchOfficialPrices, getOfficialPricingSources } from '../api'
import type {
  OfficialPricingSource,
  PricingSyncModels,
  PricingSyncValues,
} from '../types'
import {
  ConflictConfirmDialog,
  type ConflictItem,
} from './conflict-confirm-dialog'
import {
  describeSyncPrice,
  getSyncPriceCurrency,
  getSyncPriceKind,
  getUpstreamDisplayName,
  type PricingSourceSelection,
  type PricingSourceSelections,
} from './upstream-ratio-sync-helpers'
import { UpstreamRatioSyncTable } from './upstream-ratio-sync-table'

type SyncPreview = {
  conflicts: ConflictItem[]
  changes: ModelPricingChange[]
  resolutions: Record<string, PricingSyncValues>
}

export function UpstreamRatioSync() {
  const { t } = useTranslation()
  const queryClient = useQueryClient()
  const [prices, setPrices] = useState<PricingSyncModels>({})
  const [selectedSources, setSelectedSources] =
    useState<PricingSourceSelections>({})
  const [preview, setPreview] = useState<SyncPreview | null>(null)
  const sourcesQuery = useQuery({
    queryKey: ['official-pricing-sources'],
    refetchOnWindowFocus: false,
    queryFn: async () => {
      const { data } = requireServerSuccess(await getOfficialPricingSources())
      // Older servers can still return user channels and the two retired presets.
      const sources = data.filter(
        (source) =>
          source.id < 0 &&
          source.id !== -100 &&
          source.id !== -101 &&
          source.type === 0 &&
          source.status === 1 &&
          source.base_url.startsWith('https://')
      )
      if (!sources.length) {
        throw new Error(t('No official model documentation is available'))
      }
      return sources
    },
  })
  const fetchMutation = useMutation({
    mutationFn: async (sources: OfficialPricingSource[]) => {
      // Capture versions before comparing. A concurrent local edit must reject the save.
      const baseline = await getModelPricing()
      const response = await fetchOfficialPrices(
        sources.map((source) => source.id)
      )
      if (!response.success || !response.data?.prices) {
        throw createServerError(response, t('Failed to fetch official prices'))
      }
      const results = response.data.test_results
      const failures = new Map(
        results
          .filter((result) => result.status === 'error')
          .map((result) => [
            result.name,
            result.error || t('Failed to fetch official prices'),
          ])
      )
      if (results.length && failures.size === results.length) {
        throw new Error(
          Array.from(
            failures,
            ([name, message]) => `${getUpstreamDisplayName(name)}: ${message}`
          ).join(', ')
        )
      }
      const requested = new Set(
        sources.map((source) => `${source.name}(${source.id})`)
      )
      for (const row of Object.values(response.data.prices)) {
        for (const [source, quote] of Object.entries(row.upstreams)) {
          if (
            !requested.has(source) ||
            failures.has(source) ||
            getSyncPriceKind(quote) !== 'expression'
          ) {
            throw new Error(t('Failed to fetch official prices'))
          }
        }
      }
      return {
        baseline,
        priceCurrencyByModel: new Map(
          baseline.entries.map((entry) => [
            entry.model_name,
            entry.price_currency,
          ])
        ),
        prices: response.data.prices,
        differences: response.data.differences,
        failures,
      }
    },
    onMutate: () => {
      setPreview(null)
      setPrices({})
      setSelectedSources({})
    },
    onSuccess: (data) => setPrices(data.prices),
    onError: (error) =>
      handleServerError(error, t('Failed to fetch official prices')),
  })
  const syncMutation = useMutation({
    mutationFn: async (confirmed: SyncPreview) => {
      await saveModelPricing(confirmed.changes)
      return confirmed.resolutions
    },
    onSuccess: async (saved) => {
      // Keep the originally reviewed versions for models that have not been saved.
      setPrices((previous) =>
        Object.fromEntries(
          Object.entries(previous).map(([name, row]) => [
            name,
            saved[name] ? { ...row, current: saved[name] } : row,
          ])
        )
      )
      setSelectedSources({})
      setPreview(null)
      toast.success(t('Prices synced successfully'))
      await invalidateModelPricing(queryClient)
    },
    onError: (error) => handleServerError(error, t('Failed to sync prices')),
  })
  const handleSelectPrices = useCallback(
    (selected: PricingSourceSelection[]) => {
      setSelectedSources((previous) => {
        const next = { ...previous }
        for (const { model, source } of selected) {
          if (prices[model]?.upstreams[source]) next[model] = source
        }
        return next
      })
    },
    [prices]
  )
  const handleUnselectPrices = useCallback((models: string[]) => {
    setSelectedSources((previous) => {
      const next = { ...previous }
      for (const model of models) delete next[model]
      return next
    })
  }, [])
  const comparison = fetchMutation.data
  const handleApplySync = () => {
    if (!comparison) return
    const { baseline, priceCurrencyByModel } = comparison
    const resolutions: Record<string, PricingSyncValues> = {}
    const conflicts: ConflictItem[] = []
    for (const [model, source] of Object.entries(selectedSources)) {
      const row = prices[model]
      const selected = row?.upstreams[source]
      if (!selected) return
      const currency = getSyncPriceCurrency(
        row,
        priceCurrencyByModel.get(model)
      )
      resolutions[model] = selected
      conflicts.push({
        model,
        source: getUpstreamDisplayName(source),
        current: describeSyncPrice(row.current, t, currency),
        newVal: describeSyncPrice(selected, t, currency),
      })
    }
    try {
      const after = applyPriceSyncSelections(baseline.options, resolutions)
      setPreview({
        conflicts,
        resolutions,
        changes: buildPricingChanges(baseline, baseline.options, after),
      })
    } catch (error) {
      handleServerError(error, t('Failed to sync prices'))
    }
  }
  if (sourcesQuery.isPending) return <LoadingState />
  if (sourcesQuery.isError) {
    return (
      <ErrorState
        description={sourcesQuery.error.message}
        onRetry={() => void sourcesQuery.refetch()}
      />
    )
  }
  const sources = sourcesQuery.data
  const checkPrices = () => {
    syncMutation.reset()
    fetchMutation.mutate(sources)
  }
  const isLoading = fetchMutation.isPending || syncMutation.isPending
  const selectedCount = Object.keys(selectedSources).length
  const checkButton = (
    <Button variant='outline' onClick={checkPrices} disabled={isLoading}>
      <RefreshCcw className='size-4' aria-hidden />
      {t('Check official prices')}
    </Button>
  )
  return (
    <div className='flex h-full min-h-0 flex-col gap-3'>
      <OfficialVendorDocuments
        documents={sources.map((source) => ({
          name: source.name,
          url: source.base_url,
          error: comparison?.failures.get(`${source.name}(${source.id})`),
        }))}
      />
      <div className='min-h-0 flex-1'>
        {fetchMutation.isIdle && (
          <EmptyState
            title={t('Compare model prices')}
            description={t(
              'Prices are shown in each vendor’s original currency. Only confirmed changes are saved.'
            )}
            action={checkButton}
          />
        )}
        {fetchMutation.isError && (
          <ErrorState
            description={fetchMutation.error.message}
            onRetry={checkPrices}
          />
        )}
        {(fetchMutation.isPending || comparison) && (
          <UpstreamRatioSyncTable
            toolbar={checkButton}
            prices={prices}
            priceCurrencyByModel={comparison?.priceCurrencyByModel}
            differences={comparison?.differences ?? {}}
            selectedSources={selectedSources}
            isDisabled={isLoading}
            isSyncing={fetchMutation.isPending}
            onSelectPrices={handleSelectPrices}
            onUnselectPrices={handleUnselectPrices}
          />
        )}
      </div>
      <div className='flex shrink-0 flex-wrap items-center justify-between gap-2 border-t pt-3'>
        <div className='flex flex-wrap items-center gap-2'>
          <span className='text-muted-foreground text-sm' role='status'>
            {t('{{count}} selected models', { count: selectedCount })}
          </span>
          {selectedCount > 0 && (
            <Button
              variant='ghost'
              size='sm'
              disabled={isLoading}
              onClick={() => setSelectedSources({})}
            >
              {t('Clear selection')}
            </Button>
          )}
        </div>
        <Button
          onClick={handleApplySync}
          disabled={!comparison || !selectedCount || isLoading}
        >
          <CheckSquare className='size-4' aria-hidden />
          {t('Apply Sync')}
        </Button>
      </div>
      <ConflictConfirmDialog
        open={preview !== null}
        onOpenChange={(open) => {
          if (!open && !syncMutation.isPending) setPreview(null)
        }}
        conflicts={preview?.conflicts ?? []}
        onConfirm={() => {
          if (preview) syncMutation.mutate(preview)
        }}
        isLoading={syncMutation.isPending}
        error={syncMutation.error?.message}
        onReload={checkPrices}
      />
    </div>
  )
}
