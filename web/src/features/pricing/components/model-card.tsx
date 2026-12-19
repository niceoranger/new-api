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
import { ArrowUpRight } from 'lucide-react'
import { memo, useMemo, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader } from '@/components/ui/card'
import { getLobeIcon } from '@/lib/lobe-icon'
import { useSystemConfigStore } from '@/stores/system-config-store'

import {
  DEFAULT_TOKEN_UNIT,
  EXCLUDED_GROUPS,
  MODEL_TYPE_ICONS,
} from '../constants'
import { useBillingTime } from '../hooks/use-billing-time'
import { formatTierConditions } from '../lib/billing-expr'
import {
  getCardExamplePrice,
  getDynamicDisplayRatios,
  getDynamicPriceUnitLabelKey,
  getDynamicPricingSummary,
  isUnconfiguredTaskUsageModel,
  type DynamicPriceEntry,
} from '../lib/dynamic-price'
import { getModelType, parseTags } from '../lib/filters'
import { isTokenBasedModel } from '../lib/model-helpers'
import { withBasePricing } from '../lib/plugin-pricing'
import { formatPrice, formatRequestPrice } from '../lib/price'
import { taskPriceLabel, taskUsageUnitLabel } from '../lib/task-price-display'
import type { PricingModel, PriceType, TokenUnit } from '../types'
import { ModelCardPrice } from './model-card-price'
import { ModelDiscountBadge } from './model-price-cell'

export interface ModelCardProps {
  model: PricingModel
  onClick: (modelName: string) => void
  priceRate?: number
  usdExchangeRate?: number
  tokenUnit?: TokenUnit
  showRechargePrice?: boolean
  selectedGroup?: string
}

/** Token prices in the order model cards list them. */
const CARD_TOKEN_PRICE_FIELDS = [
  'inputPrice',
  'outputPrice',
  'cacheCreatePrice',
  'cacheCreate1hPrice',
  'cacheCreate12hPrice',
  'cacheReadPrice',
]

function cardPriceRank(entry: DynamicPriceEntry): number {
  const index = CARD_TOKEN_PRICE_FIELDS.indexOf(entry.field)
  return index === -1 ? CARD_TOKEN_PRICE_FIELDS.length : index
}

export const ModelCard = memo(function ModelCard(props: ModelCardProps) {
  const { t, i18n } = useTranslation()
  const tokenUnit = props.tokenUnit ?? DEFAULT_TOKEN_UNIT
  const priceRate = props.priceRate ?? 1
  const usdExchangeRate = props.usdExchangeRate ?? 1
  const showRechargePrice = props.showRechargePrice ?? false
  // Prices summarise the model-level price when ordinary requests pay it.
  const model = useMemo(() => withBasePricing(props.model), [props.model])
  const isTokenBased = isTokenBasedModel(model)
  const modelType = getModelType(model)
  const TypeIcon = modelType ? MODEL_TYPE_ICONS[modelType] : undefined
  const tags = parseTags(props.model.tags)
  const modelIconKey = props.model.icon || props.model.vendor_icon
  const modelIcon = modelIconKey ? getLobeIcon(modelIconKey, 28) : null
  const initial = props.model.model_name?.charAt(0).toUpperCase() || '?'
  const isUnconfiguredTaskUsage = isUnconfiguredTaskUsageModel(model)
  const billingTime = useBillingTime(model.billing_expr)
  const currency = useSystemConfigStore((state) => state.config.currency)
  const displayRatios = useMemo(
    () => getDynamicDisplayRatios(model, props.selectedGroup),
    [model, props.selectedGroup]
  )
  const displayGroup =
    displayRatios.group && !EXCLUDED_GROUPS.includes(displayRatios.group)
      ? displayRatios.group
      : undefined
  const dynamicPriceOptions = useMemo(
    () => ({
      now: billingTime === undefined ? undefined : new Date(billingTime),
      tokenUnit,
      showRechargePrice,
      priceRate,
      usdExchangeRate,
      ...displayRatios,
    }),
    [
      displayRatios,
      billingTime,
      tokenUnit,
      showRechargePrice,
      priceRate,
      usdExchangeRate,
    ]
  )
  const dynamicSummary = useMemo(
    () => getDynamicPricingSummary(model, dynamicPriceOptions),
    // Currency is read indirectly by the price formatter.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [model, dynamicPriceOptions, currency]
  )
  const cardExamplePrice = useMemo(
    () => getCardExamplePrice(model, dynamicPriceOptions),
    // Currency is read indirectly by the price formatter.
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [model, dynamicPriceOptions, currency]
  )
  const tokenUnitLabel = tokenUnit === 'K' ? '1K' : '1M'
  const tokenUnitDescription = t(
    tokenUnit === 'K' ? 'Per thousand tokens' : 'Per million tokens'
  )
  let cells: ReactNode[] = []
  const captions: string[] = []
  let message: ReactNode
  let discountBadge: ReactNode
  if (dynamicSummary) {
    if (dynamicSummary.isSpecialExpression) {
      message = (
        <div className='min-w-0'>
          <span className='text-warning'>
            {t('Special billing expression')}
          </span>
          <code className='text-muted-foreground mt-1 line-clamp-2 block font-mono text-xs break-all'>
            {dynamicSummary.rawExpression}
          </code>
        </div>
      )
    } else {
      // Chat pricing lists every priced field. Task pricing keeps its main
      // usage fields.
      const entries = dynamicSummary.isTaskUsage
        ? [
            ...dynamicSummary.primaryEntries.slice(
              0,
              dynamicSummary.providerCount ? 2 : undefined
            ),
            ...dynamicSummary.secondaryEntries.filter(
              (entry) =>
                entry.field === 'cacheReadPrice' && entry.unit === 'token'
            ),
          ]
        : [...dynamicSummary.entries].sort(
            (a, b) => cardPriceRank(a) - cardPriceRank(b)
          )
      cells = entries.map((entry) => {
        const unitLabelKey = getDynamicPriceUnitLabelKey(entry)
        const unitLabel = taskUsageUnitLabel(
          entry,
          i18n.language,
          unitLabelKey ? t(unitLabelKey) : tokenUnitLabel
        )
        let label: ReactNode = null
        if (entry.labelKind !== 'schema') {
          label = t(entry.shortLabel)
        } else {
          label = taskPriceLabel(
            entry.description,
            entry.shortLabel,
            i18n.language
          )
        }
        const isTokenPrice =
          !dynamicSummary.isTaskUsage && entry.unit === 'token'
        let suffix: string | undefined
        if (isTokenPrice) {
          suffix = `/${tokenUnit}`
        } else if (unitLabel) {
          suffix = ` / ${unitLabel}`
        }
        const amount = entry.formattedRange ?? entry.formatted
        // The original price and the prices of higher input-length tiers
        // stay as muted lines under the current price.
        const notes: string[] = []
        if (entry.originalFormatted) {
          notes.push(`${t('Original price')} · ${entry.originalFormatted}`)
        }
        for (const {
          conditions,
          entries: tierEntries,
        } of dynamicSummary.pricedTiers.slice(1)) {
          const higherPrice = tierEntries.find((item) => item.key === entry.key)
          const range = formatTierConditions(conditions, t, true)
          if (!higherPrice || !range) continue
          const higherAmount = higherPrice.isStartingPrice
            ? t('Minimum {{amount}}', { amount: higherPrice.formatted })
            : higherPrice.formatted
          notes.push(`${range} · ${higherAmount}`)
        }
        return (
          <ModelCardPrice
            key={entry.key}
            label={label}
            unitDescription={isTokenPrice ? tokenUnitDescription : undefined}
            price={
              entry.isStartingPrice
                ? t('Minimum {{amount}}', { amount })
                : amount
            }
            suffix={suffix}
            notes={notes}
            className={dynamicSummary.isTaskUsage ? 'col-span-full' : undefined}
          />
        )
      })
      if (cells.length === 0) {
        message = (
          <span className='text-muted-foreground text-sm'>
            {dynamicSummary.hasUnconfiguredProviders
              ? t('Usage-based billing · price not configured')
              : t('Dynamic Pricing')}
          </span>
        )
      } else {
        discountBadge = <ModelDiscountBadge entries={entries} />
      }
      if (dynamicSummary.isTimePricing) {
        captions.push(t('Current period price'))
      }
      if (dynamicSummary.isMixedBilling) {
        captions.push(t('Token or per-call pricing'))
      }
      if (cardExamplePrice) {
        captions.push(
          `${cardExamplePrice.label} ≈ ${cardExamplePrice.formatted}`
        )
      }
      if (
        dynamicSummary.isTaskUsage &&
        dynamicSummary.tierCount > 1 &&
        dynamicSummary.tier?.label &&
        !dynamicSummary.primaryEntries.some((entry) => entry.formattedRange)
      ) {
        captions.push(`(${dynamicSummary.tier.label})`)
      }
    }
  } else if (isUnconfiguredTaskUsage) {
    message = (
      <span className='text-muted-foreground text-sm'>
        {t('Usage-based billing · price not configured')}
      </span>
    )
  } else if (isTokenBased) {
    const prices: { type: PriceType; label: string }[] = [
      { type: 'input', label: t('Input') },
      { type: 'output', label: t('Output') },
      ...(model.cache_ratio != null
        ? [{ type: 'cache' as const, label: t('Cached') }]
        : []),
    ]
    cells = prices.map((price) => (
      <ModelCardPrice
        key={price.type}
        label={price.label}
        unitDescription={tokenUnitDescription}
        price={formatPrice(
          model,
          price.type,
          tokenUnit,
          showRechargePrice,
          priceRate,
          usdExchangeRate,
          props.selectedGroup
        )}
        suffix={`/${tokenUnit}`}
      />
    ))
  } else {
    cells = [
      <ModelCardPrice
        key='request'
        price={formatRequestPrice(
          model,
          showRechargePrice,
          priceRate,
          usdExchangeRate,
          props.selectedGroup
        )}
        suffix={` / ${t('request')}`}
      />,
    ]
  }

  return (
    <Card className='ring-foreground/20 hover:ring-foreground/30 h-full min-w-0 gap-3 transition-colors'>
      <CardHeader className='flex flex-row items-start gap-3'>
        <div
          aria-hidden
          className='bg-muted/50 flex size-10 shrink-0 items-center justify-center rounded-lg'
        >
          {modelIcon || (
            <span className='text-muted-foreground text-sm font-bold'>
              {initial}
            </span>
          )}
        </div>
        <div className='min-w-0 flex-1'>
          <h3
            className='line-clamp-2 font-mono text-[15px] leading-snug font-semibold [overflow-wrap:anywhere]'
            title={props.model.model_name}
          >
            {props.model.model_name}
          </h3>
          {(TypeIcon || displayGroup) && (
            <p className='text-muted-foreground mt-1 flex min-w-0 items-center gap-1.5 text-xs'>
              {TypeIcon && (
                <>
                  <TypeIcon aria-hidden='true' className='size-3.5 shrink-0' />
                  <span className='shrink-0 font-medium uppercase'>
                    {modelType}
                  </span>
                </>
              )}
              {TypeIcon && displayGroup && (
                <span aria-hidden='true' className='shrink-0'>
                  ·
                </span>
              )}
              {displayGroup && (
                <span className='truncate' title={displayGroup}>
                  {displayGroup}
                </span>
              )}
            </p>
          )}
        </div>
        <div className='flex shrink-0 items-center gap-1'>
          <CopyButton
            value={props.model.model_name}
            tooltip={t('Copy model name')}
            className='size-7'
            iconClassName='size-3.5'
          />
          <Button
            variant='ghost'
            size='icon-sm'
            aria-label={t('Details')}
            title={t('Details')}
            onClick={() => props.onClick(props.model.model_name)}
          >
            <ArrowUpRight aria-hidden='true' />
          </Button>
        </div>
      </CardHeader>
      <CardContent className='flex flex-1 flex-col gap-3'>
        <div className='flex min-w-0 flex-col gap-1.5'>
          <p className='text-muted-foreground line-clamp-2 text-[13px] leading-5 break-words'>
            {props.model.description || t('No description available.')}
          </p>
          {tags.length > 0 && (
            <div
              role='group'
              aria-label={t('Tags')}
              className='text-muted-foreground flex min-w-0 items-baseline gap-1.5 text-xs'
            >
              <span className='shrink-0'>{t('Tags')}</span>
              <span className='truncate' title={tags.join(', ')}>
                {tags.slice(0, 2).join(', ')}
              </span>
              {tags.length > 2 && (
                <span className='shrink-0' title={tags.slice(2).join(', ')}>
                  +{tags.length - 2}
                </span>
              )}
            </div>
          )}
        </div>
        <div
          role='group'
          aria-label={t('Pricing')}
          className='flex min-w-0 flex-col gap-2'
        >
          {discountBadge && <div>{discountBadge}</div>}
          {dynamicSummary?.providerCount && (
            <span className='text-muted-foreground text-xs break-words'>
              {t('{{count}} providers', {
                count: dynamicSummary.providerCount,
              })}
              {dynamicSummary.hasUnconfiguredProviders &&
                ` · ${t('Not configured for some providers')}`}
            </span>
          )}
          <div className='bg-muted/50 min-w-0 rounded-xl p-3.5'>
            {cells.length > 0 ? (
              <>
                <div className='grid grid-cols-2 gap-x-4 gap-y-4'>{cells}</div>
                {captions.length > 0 && (
                  <div className='text-muted-foreground mt-3 flex flex-col gap-1 text-xs break-words'>
                    {captions.map((caption) => (
                      <span key={caption}>{caption}</span>
                    ))}
                  </div>
                )}
              </>
            ) : (
              message
            )}
          </div>
        </div>
      </CardContent>
    </Card>
  )
})
