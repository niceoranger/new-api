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
  CheckCircle2,
  ExternalLink,
  Loader2,
  RefreshCw,
  XCircle,
} from 'lucide-react'
import { QRCodeSVG } from 'qrcode.react'
import {
  useCallback,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { getSafeHttpUrl } from '@/lib/url'

import { getDirectPayOrderStatus } from '../../api'
import { PAYMENT_TYPES } from '../../constants'
import { getPaymentIcon } from '../../lib'
import type { DirectPayOrder } from '../../types'

interface DirectPayDialogProps {
  order: DirectPayOrder | null
  onClose: () => void
  onPaid: () => void
}

export function DirectPayDialog(props: DirectPayDialogProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [status, setStatus] = useState<
    'pending' | 'success' | 'failed' | 'expired'
  >('pending')
  const [checking, setChecking] = useState(false)

  const onPaidRef = useRef(props.onPaid)
  onPaidRef.current = props.onPaid
  const mountedRef = useRef(true)
  const inFlightRef = useRef(false)
  const settledRef = useRef(false)

  useEffect(() => {
    mountedRef.current = true
    return () => {
      mountedRef.current = false
    }
  }, [])

  const order = props.order
  const tradeNo = order?.trade_no ?? ''
  const open = !!order
  const isAlipay = order?.payment_method === PAYMENT_TYPES.ALIPAY_DIRECT
  const isSubscription = tradeNo.startsWith('SUBUSR')
  const isResuming = Boolean(order?.resuming)
  const safePayUrl = getSafeHttpUrl(order?.pay_url)
  // Only qr_code is a QR payload: a gateway-generated code, or the Alipay
  // 手机网站支付 link for an application without 当面付. A pay URL is a cashier
  // page (for example WeChat's H5 page), never something to encode as a code.
  const qrValue = order?.qr_code ?? ''
  const isMobileCashier = !qrValue && Boolean(safePayUrl)
  const successMessage = isSubscription
    ? t('payment.direct.subscriptionPaySuccess')
    : t('payment.direct.paySuccess')
  // Direct pay is always charged in CNY by Alipay and WeChat Pay, independent
  // of the currency the console uses to display wallet quota.
  const formattedMoney =
    order && order.money > 0
      ? new Intl.NumberFormat(locale, {
          style: 'currency',
          currency: 'CNY',
        }).format(order.money)
      : null

  const expiresAtMs = (() => {
    if (!order?.expires_at) return 0
    const parsed = Date.parse(order.expires_at)
    return Number.isNaN(parsed) ? 0 : parsed
  })()

  const pollStatus = useCallback(
    async (manual: boolean) => {
      if (!tradeNo || settledRef.current || inFlightRef.current) return
      inFlightRef.current = true
      try {
        if (manual && mountedRef.current) setChecking(true)
        const res = await getDirectPayOrderStatus(tradeNo)
        if (!mountedRef.current) return
        const nextStatus = res.data?.status
        if (nextStatus === 'success') {
          if (!settledRef.current) {
            settledRef.current = true
            setStatus('success')
            toast.success(successMessage)
            onPaidRef.current()
          }
        } else if (nextStatus === 'expired') {
          settledRef.current = true
          setStatus('expired')
        } else if (nextStatus === 'failed' || nextStatus === 'refunded') {
          // The gateway rejected or closed the payment. Stop polling and tell
          // the user, instead of leaving the dialog on the QR code forever.
          settledRef.current = true
          setStatus('failed')
        } else if (manual) {
          toast.info(t('payment.direct.stillPending'))
        }
      } catch {
        if (manual && mountedRef.current) {
          toast.error(t('payment.direct.queryFailed'))
        }
      } finally {
        inFlightRef.current = false
        if (manual && mountedRef.current) setChecking(false)
      }
    },
    [tradeNo, successMessage, t]
  )

  useEffect(() => {
    settledRef.current = false
    inFlightRef.current = false
    setStatus('pending')
  }, [tradeNo])

  useEffect(() => {
    if (!tradeNo || status !== 'pending') return
    if (isResuming) {
      void pollStatus(false)
    }
    const timer = window.setInterval(() => {
      if (expiresAtMs > 0 && Date.now() > expiresAtMs + 120_000) {
        settledRef.current = true
        setStatus('expired')
        return
      }
      void pollStatus(false)
    }, 3000)
    // The H5 cashier opens in a new tab. Re-check as soon as the user comes
    // back instead of waiting for the next interval.
    const resume = () => {
      if (document.visibilityState === 'visible') {
        void pollStatus(false)
      }
    }
    document.addEventListener('visibilitychange', resume)
    window.addEventListener('focus', resume)
    return () => {
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', resume)
      window.removeEventListener('focus', resume)
    }
  }, [tradeNo, status, isResuming, expiresAtMs, pollStatus])

  let formattedExpiry: string | null = null
  if (order?.expires_at) {
    const parsedExpiry = new Date(order.expires_at)
    if (!Number.isNaN(parsedExpiry.getTime())) {
      formattedExpiry = parsedExpiry.toLocaleTimeString(locale, {
        hour: '2-digit',
        minute: '2-digit',
      })
    }
  }

  let dialogDescription: string
  if (isResuming) {
    dialogDescription = t('payment.direct.resumingHint')
  } else if (isMobileCashier) {
    dialogDescription = isAlipay
      ? t('payment.direct.mobileAlipayHint')
      : t('payment.direct.mobileWxpayHint')
  } else {
    dialogDescription = isAlipay
      ? t('payment.direct.scanAlipayHint')
      : t('payment.direct.scanWxpayHint')
  }

  const renderStatusContent = () => {
    if (status === 'success') {
      return (
        <div className='flex flex-col items-center gap-2 py-6 text-center'>
          <CheckCircle2 className='h-12 w-12 text-emerald-500' />
          <p className='text-base font-medium'>{successMessage}</p>
        </div>
      )
    }
    if (status === 'expired') {
      return (
        <div className='flex flex-col items-center gap-2 py-6 text-center'>
          <XCircle className='text-destructive h-12 w-12' />
          <p className='text-base font-medium'>
            {t('payment.direct.orderExpired')}
          </p>
        </div>
      )
    }
    if (status === 'failed') {
      return (
        <div className='flex flex-col items-center gap-2 py-6 text-center'>
          <XCircle className='text-destructive h-12 w-12' />
          <p className='text-base font-medium'>
            {t('payment.direct.orderFailed')}
          </p>
        </div>
      )
    }
    let payTargetContent: ReactNode = null
    if (qrValue) {
      // A long payload such as Alipay's 手机网站支付 link makes a dense code;
      // the larger size keeps every module wide enough for a phone camera.
      const qrSize = qrValue.length > 500 ? 288 : 216
      payTargetContent = (
        <div className='rounded-xl border bg-white p-4 shadow-xs'>
          <QRCodeSVG value={qrValue} size={qrSize} level='M' marginSize={0} />
        </div>
      )
    } else if (safePayUrl) {
      payTargetContent = (
        <div className='flex w-full flex-col items-center gap-3 py-2 text-center'>
          <p className='text-muted-foreground text-sm'>
            {t('payment.direct.mobileRedirectHint')}
          </p>
          <Button
            type='button'
            className='w-full sm:w-auto'
            onClick={() => {
              window.open(safePayUrl, '_blank', 'noopener')
            }}
          >
            <ExternalLink className='mr-1.5 h-4 w-4' />
            {t('payment.direct.openPayUrl')}
          </Button>
        </div>
      )
    } else if (!isResuming) {
      payTargetContent = (
        <p className='text-muted-foreground py-4 text-center text-sm'>
          {t('payment.direct.missingPayTarget')}
        </p>
      )
    }

    return (
      <>
        {payTargetContent}

        {qrValue && safePayUrl ? (
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={() => {
              window.open(safePayUrl, '_blank', 'noopener')
            }}
          >
            <ExternalLink className='mr-1.5 h-3.5 w-3.5' />
            {t('payment.direct.openPayUrl')}
          </Button>
        ) : null}

        <div className='text-muted-foreground flex items-center gap-2 text-xs'>
          <Loader2 className='h-3.5 w-3.5 animate-spin' />
          <span>{t('payment.direct.pollingHint')}</span>
        </div>
      </>
    )
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(nextOpen) => {
        if (!nextOpen) props.onClose()
      }}
      title={
        isAlipay
          ? t('payment.direct.alipayPayTitle')
          : t('payment.direct.wxpayPayTitle')
      }
      description={dialogDescription}
      contentClassName='max-sm:w-[calc(100vw-1.5rem)] sm:max-w-md'
      titleClassName='text-lg font-semibold'
      contentHeight='auto'
      bodyClassName='space-y-4'
      footer={
        <div className='flex w-full flex-wrap items-center justify-end gap-2'>
          {status === 'pending' && (
            <Button
              type='button'
              variant='outline'
              onClick={() => void pollStatus(true)}
              disabled={checking}
            >
              {checking ? (
                <Loader2 className='mr-2 h-4 w-4 animate-spin' />
              ) : (
                <RefreshCw className='mr-2 h-4 w-4' />
              )}
              {t('payment.direct.checkNow')}
            </Button>
          )}
          <Button type='button' onClick={props.onClose}>
            {status === 'success' ? t('Done') : t('Close')}
          </Button>
        </div>
      }
    >
      {order ? (
        <div className='flex flex-col items-center gap-4 py-2'>
          {formattedMoney ? (
            <div className='flex items-center gap-2 text-2xl font-bold tracking-tight'>
              {getPaymentIcon(order.payment_method, 'h-6 w-6')}
              <span>{formattedMoney}</span>
            </div>
          ) : null}

          {renderStatusContent()}

          <div className='bg-muted/40 text-muted-foreground w-full space-y-1 rounded-lg px-3 py-2 text-xs'>
            <div className='flex items-center justify-between gap-2'>
              <span>{t('payment.direct.orderNo')}</span>
              <span className='font-mono text-[11px]'>{order.trade_no}</span>
            </div>
            {formattedExpiry && status === 'pending' && (
              <div className='flex items-center justify-between gap-2'>
                <span>{t('payment.direct.expiresAt')}</span>
                <span>{formattedExpiry}</span>
              </div>
            )}
          </div>
        </div>
      ) : null}
    </Dialog>
  )
}
