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
  Component,
  useCallback,
  useEffect,
  useRef,
  useState,
  type ReactNode,
} from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { ConfirmDialog } from '@/components/confirm-dialog'
import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'
import { handleServerError } from '@/lib/handle-server-error'
import { requireServerSuccess } from '@/lib/server-error-message'
import { getSafeHttpUrl } from '@/lib/url'

import {
  cancelSubscriptionDirectPayOrder,
  getDirectPayOrderStatus,
} from '../../api'
import { PAYMENT_TYPES } from '../../constants'
import { formatPayMoney, getPaymentIcon } from '../../lib'
import type { DirectPayOrder, DirectPayOrderStatusResponse } from '../../types'

interface DirectPayDialogProps {
  order: DirectPayOrder | null
  onClose: () => void
  onPaid: () => void
}

const FALLBACK_POLL_MAX_MS = 30 * 60_000

// Guard QRCodeSVG against oversized payloads that exceed QR byte capacity so
// the checkout dialog degrades to the external payment link instead of crashing.
class QrCodeErrorBoundary extends Component<
  { resetKey: string; fallback: ReactNode; children: ReactNode },
  { hasError: boolean; lastKey: string }
> {
  state = { hasError: false, lastKey: '' }

  static getDerivedStateFromError() {
    return { hasError: true }
  }

  static getDerivedStateFromProps(
    props: { resetKey: string },
    state: { hasError: boolean; lastKey: string }
  ) {
    if (props.resetKey !== state.lastKey) {
      return { hasError: false, lastKey: props.resetKey }
    }
    return null
  }

  render() {
    return this.state.hasError ? this.props.fallback : this.props.children
  }
}

export function DirectPayDialog(props: DirectPayDialogProps) {
  const { t, i18n } = useTranslation()
  const locale = toIntlLocale(i18n.resolvedLanguage || i18n.language)
  const [status, setStatus] = useState<
    'pending' | 'success' | 'failed' | 'expired' | 'paid_pending_review'
  >('pending')
  const [checking, setChecking] = useState(false)
  const [confirmCancel, setConfirmCancel] = useState(false)
  const [resolvedPaymentMethod, setResolvedPaymentMethod] = useState('')
  const [pollingStopped, setPollingStopped] = useState(false)

  const onPaidRef = useRef(props.onPaid)
  onPaidRef.current = props.onPaid
  const mountedRef = useRef(true)
  const inFlightRef = useRef<Promise<DirectPayOrderStatusResponse> | null>(null)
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
  const effectivePaymentMethod =
    resolvedPaymentMethod || order?.payment_method || ''
  const isAlipay = effectivePaymentMethod === PAYMENT_TYPES.ALIPAY_DIRECT
  const isWxpay = effectivePaymentMethod === PAYMENT_TYPES.WXPAY_DIRECT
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
      ? formatPayMoney(order.money, order.payment_method, locale)
      : null

  const expiresAtMs = (() => {
    if (!order?.expires_at) return 0
    const parsed = Date.parse(order.expires_at)
    return Number.isNaN(parsed) ? 0 : parsed
  })()

  const checkOrder = useCallback(
    async (action: 'poll' | 'manual' | 'cancel') => {
      const cancel = action === 'cancel'
      if (!tradeNo || settledRef.current || (inFlightRef.current && !cancel)) {
        return
      }
      // A cancellation supersedes a background poll for the same order.
      const request = cancel
        ? cancelSubscriptionDirectPayOrder(tradeNo)
        : getDirectPayOrderStatus(tradeNo)
      inFlightRef.current = request
      try {
        if (action !== 'poll') setChecking(true)
        const res = requireServerSuccess(await request)
        if (!mountedRef.current || inFlightRef.current !== request) return
        if (res.data?.payment_method) {
          setResolvedPaymentMethod(res.data.payment_method)
        }
        const nextStatus = res.data?.status
        if (nextStatus === 'success') {
          if (!settledRef.current) {
            settledRef.current = true
            setStatus('success')
            toast.success(successMessage)
            onPaidRef.current()
          }
        } else if (
          nextStatus === 'expired' ||
          nextStatus === 'paid_pending_review'
        ) {
          settledRef.current = true
          setStatus(nextStatus)
        } else if (nextStatus === 'failed' || nextStatus === 'refunded') {
          // The gateway rejected or closed the payment. Stop polling and tell
          // the user, instead of leaving the dialog on the QR code forever.
          settledRef.current = true
          setStatus('failed')
        } else if (action !== 'poll') {
          toast.info(t('payment.direct.stillPending'))
        }
      } catch (error) {
        if (
          action !== 'poll' &&
          mountedRef.current &&
          inFlightRef.current === request
        ) {
          handleServerError(error, t('payment.direct.queryFailed'))
        }
      } finally {
        if (mountedRef.current && inFlightRef.current === request) {
          inFlightRef.current = null
          if (action !== 'poll') setChecking(false)
          if (cancel || settledRef.current) setConfirmCancel(false)
        }
      }
    },
    [tradeNo, successMessage, t]
  )

  useEffect(() => {
    settledRef.current = false
    inFlightRef.current = null
    setConfirmCancel(false)
    setChecking(false)
    setResolvedPaymentMethod('')
    setPollingStopped(false)
    setStatus('pending')
  }, [tradeNo])

  useEffect(() => {
    if (!tradeNo || status !== 'pending') return
    const startedAt = Date.now()
    if (isResuming) {
      void checkOrder('poll')
    }
    const timer = window.setInterval(() => {
      // Payment may have completed before the local expiry timer fired.
      if (inFlightRef.current) return
      if (expiresAtMs > 0 && Date.now() > expiresAtMs + 120_000) {
        settledRef.current = true
        setStatus('expired')
        return
      }
      if (expiresAtMs === 0 && Date.now() - startedAt > FALLBACK_POLL_MAX_MS) {
        window.clearInterval(timer)
        setPollingStopped(true)
        return
      }
      void checkOrder('poll')
    }, 3000)
    // The H5 cashier opens in a new tab. Re-check as soon as the user comes
    // back instead of waiting for the next interval.
    const resume = () => {
      if (document.visibilityState === 'visible') {
        void checkOrder('poll')
      }
    }
    document.addEventListener('visibilitychange', resume)
    window.addEventListener('focus', resume)
    return () => {
      window.clearInterval(timer)
      document.removeEventListener('visibilitychange', resume)
      window.removeEventListener('focus', resume)
    }
  }, [tradeNo, status, isResuming, expiresAtMs, checkOrder])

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
    if (status === 'paid_pending_review') {
      return (
        <p className='py-6 text-center text-base font-medium'>
          {t('Payment received, awaiting review')}
        </p>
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
    const payUrlFallback = safePayUrl ? (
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
    ) : (
      <p className='text-muted-foreground py-4 text-center text-sm'>
        {t('payment.direct.missingPayTarget')}
      </p>
    )
    let payTargetContent: ReactNode = null
    if (qrValue) {
      // A long payload such as Alipay's 手机网站支付 link makes a dense code;
      // the larger size keeps every module wide enough for a phone camera.
      const qrSize = qrValue.length > 500 ? 288 : 216
      payTargetContent = (
        <QrCodeErrorBoundary resetKey={qrValue} fallback={payUrlFallback}>
          <div className='max-w-full overflow-hidden rounded-xl border bg-white p-4 shadow-xs'>
            <QRCodeSVG
              value={qrValue}
              size={qrSize}
              level='M'
              marginSize={2}
              className='h-auto max-w-full'
            />
          </div>
        </QrCodeErrorBoundary>
      )
    } else if (safePayUrl || !isResuming) {
      payTargetContent = payUrlFallback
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
          {pollingStopped ? (
            <span>{t('Automatic status checks paused. Click Check now to refresh.')}</span>
          ) : (
            <>
              <Loader2 className='h-3.5 w-3.5 animate-spin' />
              <span>{t('payment.direct.pollingHint')}</span>
            </>
          )}
        </div>
      </>
    )
  }

  let dialogTitle = t('Confirm Payment')
  if (isAlipay) {
    dialogTitle = t('payment.direct.alipayPayTitle')
  } else if (isWxpay) {
    dialogTitle = t('payment.direct.wxpayPayTitle')
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(nextOpen) => {
        if (!nextOpen) props.onClose()
      }}
      title={dialogTitle}
      description={status === 'pending' ? dialogDescription : undefined}
      contentClassName='max-sm:w-[calc(100vw-1.5rem)] sm:max-w-md'
      titleClassName='text-lg font-semibold'
      contentHeight='auto'
      bodyClassName='space-y-4'
      footer={
        <div className='flex w-full flex-wrap items-center justify-end gap-2'>
          {isSubscription && status === 'pending' && (
            <Button
              type='button'
              variant='destructive'
              disabled={checking}
              onClick={() => setConfirmCancel(true)}
            >
              {t('Cancel Order')}
            </Button>
          )}
          {status === 'pending' && (
            <Button
              type='button'
              variant='outline'
              onClick={() => void checkOrder('manual')}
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
              {getPaymentIcon(effectivePaymentMethod, 'h-6 w-6')}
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
      {isSubscription && status === 'pending' && (
        <ConfirmDialog
          open={confirmCancel}
          onOpenChange={(open) => !checking && setConfirmCancel(open)}
          title={t('Cancel Order')}
          desc={t('Cancel unpaid subscription order {{order}}?', {
            order: tradeNo,
          })}
          confirmText={t('Confirm')}
          destructive
          isLoading={checking}
          handleConfirm={() => void checkOrder('cancel')}
        />
      )}
    </Dialog>
  )
}
