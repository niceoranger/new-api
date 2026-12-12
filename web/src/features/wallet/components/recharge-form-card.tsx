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
import { Gift, ExternalLink, Loader2, Receipt, WalletCards } from 'lucide-react'
import { useState, useEffect } from 'react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription } from '@/components/ui/alert'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardHeader } from '@/components/ui/card'
import { IconBadge } from '@/components/ui/icon-badge'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Skeleton } from '@/components/ui/skeleton'
import { TitledCard } from '@/components/ui/titled-card'
import { toIntlLocale } from '@/i18n/languages'
import { cn } from '@/lib/utils'

import {
  formatPayMoney,
  formatTopUpAmount,
  getDiscountLabel,
  getPaymentIcon,
  getMinTopupAmount,
  getMinTopupForMethod,
  isCnyPricedTopUp,
  parseCnyAmount,
} from '../lib'
import type {
  PaymentMethod,
  PresetAmount,
  TopupInfo,
  CreemProduct,
  WaffoPayMethod,
} from '../types'
import { CreemProductsSection } from './creem-products-section'
import { PaymentMethodOption } from './payment-method-option'

interface RechargeFormCardProps {
  topupInfo: TopupInfo | null
  presetAmounts: PresetAmount[]
  selectedPreset: number | null
  onSelectPreset: (preset: PresetAmount) => void
  topupAmount: number
  onTopupAmountChange: (amount: number) => void
  selectedPaymentMethod: PaymentMethod | undefined
  onPaymentMethodSelect: (method: PaymentMethod) => void
  selectedWaffoMethodIndex?: number | null
  /** Whether amounts are the CNY to add to the wallet rather than whole units */
  amountsInCny?: boolean
  paymentAmount: number
  calculating: boolean
  onConfirmPay: () => void
  redemptionCode: string
  onRedemptionCodeChange: (code: string) => void
  onRedeem: () => void
  redeeming: boolean
  topupLink?: string
  loading?: boolean
  onOpenBilling?: () => void
  creemProducts?: CreemProduct[]
  enableCreemTopup?: boolean
  onCreemProductSelect?: (product: CreemProduct) => void
  enableWaffoTopup?: boolean
  waffoPayMethods?: WaffoPayMethod[]
  waffoMinTopup?: number
  onWaffoMethodSelect?: (method: WaffoPayMethod, index: number) => void
  enableWaffoPancakeTopup?: boolean
}

export function RechargeFormCard({
  topupInfo,
  presetAmounts,
  selectedPreset,
  onSelectPreset,
  topupAmount,
  onTopupAmountChange,
  selectedPaymentMethod,
  onPaymentMethodSelect,
  selectedWaffoMethodIndex,
  amountsInCny = false,
  paymentAmount,
  calculating,
  onConfirmPay,
  redemptionCode,
  onRedemptionCodeChange,
  onRedeem,
  redeeming,
  topupLink,
  loading,
  onOpenBilling,
  creemProducts,
  enableCreemTopup,
  onCreemProductSelect,
  enableWaffoTopup,
  waffoPayMethods,
  waffoMinTopup,
  onWaffoMethodSelect,
  enableWaffoPancakeTopup,
}: RechargeFormCardProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [localAmount, setLocalAmount] = useState(topupAmount.toString())

  useEffect(() => {
    // Empty string must survive, otherwise the field can never be cleared
    setLocalAmount((prev) => {
      if (prev === '' && topupAmount === 0) return prev
      // Keep what the user is typing, such as a trailing dot, while it still
      // reads as the amount. A whole-unit amount has no decimals, so a
      // fractional text no longer stands for it.
      const typed = amountsInCny
        ? Number.parseFloat(prev)
        : Number.parseInt(prev)
      const isSameAmount = (typed || 0) === topupAmount
      const keepsWholeUnits =
        amountsInCny || prev.trim() === topupAmount.toString()
      return isSameAmount && keepsWholeUnits ? prev : topupAmount.toString()
    })
  }, [topupAmount, amountsInCny])

  const handleAmountChange = (value: string) => {
    setLocalAmount(value)
    // A CNY amount carries at most two decimals
    const numValue = amountsInCny
      ? parseCnyAmount(value)
      : Number.parseInt(value) || 0
    if (numValue >= 0) {
      onTopupAmountChange(numValue)
    }
  }

  const hasConfigurableTopup =
    topupInfo?.enable_online_topup ||
    topupInfo?.enable_direct_pay_topup ||
    topupInfo?.enable_stripe_topup ||
    enableWaffoTopup ||
    enableWaffoPancakeTopup
  const hasAnyTopup = hasConfigurableTopup || enableCreemTopup
  const hasStandardPaymentMethods =
    Array.isArray(topupInfo?.pay_methods) && topupInfo.pay_methods.length > 0
  const hasWaffoPaymentMethods =
    Array.isArray(waffoPayMethods) && waffoPayMethods.length > 0
  const hasSelectablePaymentMethod =
    hasStandardPaymentMethods || hasWaffoPaymentMethods
  const minTopup = getMinTopupAmount(topupInfo)
  const redemptionEnabled = topupInfo?.enable_redemption !== false

  // The confirm button pays only with a method whose minimum the chosen amount
  // reaches, and only after the gateway has quoted a price for that pair.
  const canPay =
    !!selectedPaymentMethod &&
    topupAmount >= getMinTopupForMethod(topupInfo, selectedPaymentMethod) &&
    paymentAmount > 0 &&
    !calculating
  const confirmLabel = t('Confirm payment {{amount}}', {
    amount: formatPayMoney(paymentAmount, selectedPaymentMethod?.type, locale),
  })

  if (loading) {
    return (
      <Card data-card-hover='false' className='gap-0 overflow-hidden py-0'>
        <CardHeader className='border-b p-3 !pb-3 sm:p-5 sm:!pb-5'>
          <Skeleton className='h-6 w-32' />
          <Skeleton className='mt-2 h-4 w-48' />
        </CardHeader>
        <CardContent className='space-y-4 p-3 sm:space-y-6 sm:p-5'>
          <div className='space-y-4 sm:space-y-6'>
            {/* Preset Amounts Skeleton */}
            <div className='space-y-3'>
              <Skeleton className='h-3 w-16' />
              <div className='grid grid-cols-3 gap-1.5 sm:gap-3'>
                {Array.from({ length: 6 }, (_, index) => `preset-${index}`).map(
                  (key) => (
                    <Skeleton key={key} className='h-12 rounded-lg sm:h-14' />
                  )
                )}
              </div>
            </div>

            {/* Custom Amount Input Skeleton */}
            <div className='space-y-3'>
              <Skeleton className='h-3 w-28' />
              <Skeleton className='h-[42px] w-full' />
            </div>

            {/* Payment Methods Skeleton */}
            <div className='space-y-3'>
              <Skeleton className='h-3 w-32' />
              <div className='flex flex-wrap gap-3'>
                {['primary', 'secondary', 'tertiary'].map((key) => (
                  <Skeleton key={key} className='h-14 w-40 rounded-lg' />
                ))}
              </div>
            </div>

            {/* Confirm Button Skeleton */}
            <Skeleton className='h-11 w-full rounded-lg sm:h-12' />
          </div>

          {/* Redemption Code Section Skeleton */}
          <div className='space-y-3 border-t pt-8'>
            <Skeleton className='h-3 w-24' />
            <div className='flex gap-2'>
              <Skeleton className='h-10 flex-1' />
              <Skeleton className='h-10 w-20' />
            </div>
          </div>
        </CardContent>
      </Card>
    )
  }

  return (
    <TitledCard
      title={t('Add Funds')}
      description={t('Choose an amount and payment method')}
      icon={<WalletCards className='h-4 w-4' />}
      iconTone='success'
      disableHoverEffect
      action={
        onOpenBilling ? (
          <Button
            variant='outline'
            size='sm'
            onClick={onOpenBilling}
            className='w-full gap-2 sm:w-auto'
          >
            <Receipt className='h-4 w-4' />
            {t('Order History')}
          </Button>
        ) : null
      }
      contentClassName='space-y-4 sm:space-y-6'
    >
      {/* Online Topup Section */}
      {hasAnyTopup ? (
        <div className='space-y-4 sm:space-y-6'>
          {hasConfigurableTopup && (
            <>
              {presetAmounts.length > 0 && (
                <div className='space-y-2.5 sm:space-y-3'>
                  <Label className='text-muted-foreground text-xs font-medium tracking-wider uppercase'>
                    {t('Amount')}
                  </Label>
                  <div className='grid grid-cols-3 gap-1.5 sm:gap-3'>
                    {presetAmounts.map((preset) => {
                      const discount =
                        preset.discount ||
                        topupInfo?.discount?.[preset.value] ||
                        1.0
                      const selected = selectedPreset === preset.value
                      return (
                        <Button
                          key={preset.value}
                          type='button'
                          variant='outline'
                          aria-pressed={selected}
                          onClick={() => onSelectPreset(preset)}
                          className={cn(
                            'flex h-12 min-w-0 flex-col items-center justify-center rounded-lg px-2 text-base font-semibold tabular-nums sm:h-14 sm:px-3 sm:text-lg',
                            selected
                              ? 'border-foreground bg-foreground/5 dark:border-foreground dark:bg-foreground/10'
                              : 'border-muted'
                          )}
                        >
                          <span className='max-w-full truncate'>
                            {formatTopUpAmount(
                              preset.value,
                              amountsInCny,
                              locale
                            )}
                          </span>
                          {discount < 1.0 && (
                            <span className='text-xs font-medium text-green-600'>
                              {getDiscountLabel(discount, t)}
                            </span>
                          )}
                        </Button>
                      )
                    })}
                  </div>
                </div>
              )}

              <div className='space-y-2.5 sm:space-y-3'>
                <Label
                  htmlFor='topup-amount'
                  className='text-muted-foreground text-xs font-medium tracking-wider uppercase'
                >
                  {t('Custom Amount')}
                </Label>
                <Input
                  id='topup-amount'
                  type='number'
                  step={amountsInCny ? 0.01 : 1}
                  value={localAmount}
                  onChange={(e) => handleAmountChange(e.target.value)}
                  min={minTopup}
                  placeholder={t('Minimum {{amount}}', {
                    amount: formatTopUpAmount(minTopup, amountsInCny, locale),
                  })}
                  className='h-9 text-base sm:h-10 sm:text-lg'
                />
              </div>

              <div className='space-y-2.5 sm:space-y-3'>
                <Label className='text-muted-foreground text-xs font-medium tracking-wider uppercase'>
                  {t('Payment Method')}
                </Label>
                {hasStandardPaymentMethods ? (
                  <div className='grid grid-cols-2 gap-1.5 sm:gap-3 lg:grid-cols-3'>
                    {topupInfo?.pay_methods?.map((method) => {
                      const methodMinTopup = getMinTopupForMethod(
                        topupInfo,
                        method
                      )
                      return (
                        <PaymentMethodOption
                          key={method.type}
                          name={method.name}
                          icon={getPaymentIcon(
                            method.type,
                            'h-4 w-4',
                            method.icon,
                            method.name
                          )}
                          selected={selectedPaymentMethod?.type === method.type}
                          minimum={
                            methodMinTopup > topupAmount
                              ? methodMinTopup
                              : undefined
                          }
                          minimumInCny={isCnyPricedTopUp(
                            topupInfo?.amount_unit,
                            method.type
                          )}
                          onSelect={() => onPaymentMethodSelect(method)}
                        />
                      )
                    })}
                  </div>
                ) : null}
                {!hasStandardPaymentMethods && !hasWaffoPaymentMethods && (
                  <Alert>
                    <AlertDescription>
                      {t(
                        'No payment methods available. Please contact administrator.'
                      )}
                    </AlertDescription>
                  </Alert>
                )}
              </div>

              {enableWaffoTopup &&
                hasWaffoPaymentMethods &&
                onWaffoMethodSelect && (
                  <div className='space-y-2.5 sm:space-y-3'>
                    <Label className='text-muted-foreground text-xs font-medium tracking-wider uppercase'>
                      {t('Waffo Payment')}
                    </Label>
                    <div className='grid grid-cols-2 gap-1.5 sm:gap-3 lg:grid-cols-3'>
                      {waffoPayMethods?.map((method, index) => {
                        const waffoMin = waffoMinTopup || 0
                        return (
                          <PaymentMethodOption
                            key={`${method.payMethodType ?? 'unknown'}-${method.payMethodName ?? method.name}`}
                            name={method.name}
                            icon={
                              method.icon ? (
                                <img
                                  src={method.icon}
                                  alt={method.name}
                                  className='h-4 w-4 object-contain'
                                />
                              ) : (
                                getPaymentIcon('waffo')
                              )
                            }
                            selected={selectedWaffoMethodIndex === index}
                            minimum={
                              waffoMin > topupAmount ? waffoMin : undefined
                            }
                            onSelect={() => onWaffoMethodSelect(method, index)}
                          />
                        )
                      })}
                    </div>
                  </div>
                )}

              {hasSelectablePaymentMethod && (
                <Button
                  type='button'
                  size='lg'
                  className='h-11 w-full text-base font-semibold sm:h-12'
                  disabled={!canPay}
                  aria-busy={calculating}
                  // While quoting, the visible amount is a placeholder and the
                  // name must not announce the previous quote
                  aria-label={calculating ? t('Confirm Payment') : confirmLabel}
                  onClick={onConfirmPay}
                >
                  {calculating ? (
                    <Skeleton className='h-4 w-32' />
                  ) : (
                    confirmLabel
                  )}
                </Button>
              )}
            </>
          )}
        </div>
      ) : (
        <Alert>
          <AlertDescription>
            {t(
              'Online topup is not enabled. Please use redemption code or contact administrator.'
            )}
          </AlertDescription>
        </Alert>
      )}

      {/* Creem Products Section */}
      {enableCreemTopup &&
        Array.isArray(creemProducts) &&
        creemProducts.length > 0 &&
        onCreemProductSelect && (
          <div className='space-y-2.5 border-t pt-4 sm:space-y-3 sm:pt-6'>
            <Label className='text-muted-foreground text-xs font-medium tracking-wider uppercase'>
              {t('Creem Payment')}
            </Label>
            <CreemProductsSection
              products={creemProducts}
              onProductSelect={onCreemProductSelect}
            />
          </div>
        )}

      {/* Redemption Code Section */}
      {redemptionEnabled ? (
        <div className='space-y-2.5 border-t pt-4 sm:space-y-3 sm:pt-6'>
          <div className='flex items-center gap-2'>
            <IconBadge tone='warning' size='xs'>
              <Gift />
            </IconBadge>
            <Label
              htmlFor='redemption-code'
              className='text-muted-foreground text-xs font-medium tracking-wider uppercase'
            >
              {t('Have a Code?')}
            </Label>
          </div>
          <div className='grid grid-cols-[minmax(0,1fr)_auto] gap-2'>
            <Input
              id='redemption-code'
              value={redemptionCode}
              onChange={(e) => onRedemptionCodeChange(e.target.value)}
              placeholder={t('Enter your redemption code')}
              className='h-9 min-w-0'
            />
            <Button
              onClick={onRedeem}
              disabled={redeeming}
              variant='outline'
              className='h-9 px-4'
            >
              {redeeming && <Loader2 className='mr-2 h-4 w-4 animate-spin' />}
              {t('Redeem')}
            </Button>
          </div>
          {topupLink && (
            <p className='text-muted-foreground text-xs'>
              {t('Need a redemption code?')}{' '}
              <a
                href={topupLink}
                target='_blank'
                rel='noopener noreferrer'
                className='inline-flex items-center gap-1 underline-offset-4 hover:underline'
              >
                {t('Get one here')}
                <ExternalLink className='h-3 w-3' />
              </a>
            </p>
          )}
        </div>
      ) : (
        <Alert className='border-t'>
          <AlertDescription>
            {t(
              'Redemption codes are disabled until the administrator confirms compliance terms.'
            )}
          </AlertDescription>
        </Alert>
      )}
    </TitledCard>
  )
}
