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
import { CheckCircle2, ExternalLink, Loader2, RefreshCw, XCircle } from 'lucide-react'
import { QRCodeSVG } from 'qrcode.react'
import { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { toast } from 'sonner'

import { Dialog } from '@/components/dialog'
import { Button } from '@/components/ui/button'
import { toIntlLocale } from '@/i18n/languages'

import { getSub2ApiMerchantOrderStatus } from '../../api'
import { PAYMENT_TYPES } from '../../constants'
import { getPaymentIcon } from '../../lib'
import type { Sub2ApiMerchantOrder } from '../../types'

interface Sub2ApiMerchantPayDialogProps {
  order: Sub2ApiMerchantOrder | null
  onClose: () => void
  onPaid: () => void
}

export function Sub2ApiMerchantPayDialog(props: Sub2ApiMerchantPayDialogProps) {
  const { t, i18n } = useTranslation()
  const [status, setStatus] = useState<'pending' | 'success' | 'expired'>(
    'pending'
  )
  const [checking, setChecking] = useState(false)

  const order = props.order
  const open = !!order
  const isAlipay = order?.payment_method === PAYMENT_TYPES.SUB2API_ALIPAY
  const qrValue = order?.qr_code || order?.pay_url || ''
  const payUrl = order?.pay_url || ''

  const pollStatus = useCallback(
    async (manual: boolean) => {
      if (!order?.trade_no) return
      try {
        if (manual) setChecking(true)
        const res = await getSub2ApiMerchantOrderStatus(order.trade_no)
        const nextStatus = res.data?.status
        if (nextStatus === 'success') {
          setStatus('success')
          toast.success(t('payment.sub2api.paySuccess'))
          props.onPaid()
        } else if (nextStatus === 'expired') {
          setStatus('expired')
        } else if (manual) {
          toast.info(t('payment.sub2api.stillPending'))
        }
      } catch {
        if (manual) {
          toast.error(t('payment.sub2api.queryFailed'))
        }
      } finally {
        if (manual) setChecking(false)
      }
    },
    [order?.trade_no, props, t]
  )

  useEffect(() => {
    setStatus('pending')
  }, [order?.trade_no])

  useEffect(() => {
    if (!order?.trade_no || status !== 'pending') return
    const timer = window.setInterval(() => {
      void pollStatus(false)
    }, 3000)
    return () => window.clearInterval(timer)
  }, [order?.trade_no, status, pollStatus])

  const formattedExpiry = order?.expires_at
    ? new Date(order.expires_at).toLocaleTimeString(
        toIntlLocale(i18n.language),
        { hour: '2-digit', minute: '2-digit' }
      )
    : null

  const renderStatusContent = () => {
    if (status === 'success') {
      return (
        <div className='flex flex-col items-center gap-2 py-6 text-center'>
          <CheckCircle2 className='h-12 w-12 text-emerald-500' />
          <p className='text-base font-medium'>
            {t('payment.sub2api.paySuccess')}
          </p>
        </div>
      )
    }
    if (status === 'expired') {
      return (
        <div className='flex flex-col items-center gap-2 py-6 text-center'>
          <XCircle className='text-destructive h-12 w-12' />
          <p className='text-base font-medium'>
            {t('payment.sub2api.orderExpired')}
          </p>
        </div>
      )
    }
    return (
      <>
        {qrValue ? (
          <div className='rounded-xl border bg-white p-4 shadow-xs'>
            <QRCodeSVG
              value={qrValue}
              size={216}
              level='M'
              includeMargin={false}
            />
          </div>
        ) : null}

        {payUrl ? (
          <Button
            type='button'
            variant='outline'
            size='sm'
            onClick={() => {
              window.open(payUrl, '_blank', 'noopener,noreferrer')
            }}
          >
            <ExternalLink className='mr-1.5 h-3.5 w-3.5' />
            {t('payment.sub2api.openPayUrl')}
          </Button>
        ) : null}

        <div className='text-muted-foreground flex items-center gap-2 text-xs'>
          <Loader2 className='h-3.5 w-3.5 animate-spin' />
          <span>{t('payment.sub2api.pollingHint')}</span>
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
          ? t('payment.sub2api.alipayPayTitle')
          : t('payment.sub2api.wxpayPayTitle')
      }
      description={
        isAlipay
          ? t('payment.sub2api.scanAlipayHint')
          : t('payment.sub2api.scanWxpayHint')
      }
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
              {t('payment.sub2api.checkNow')}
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
          <div className='flex items-center gap-2 text-2xl font-bold tracking-tight'>
            {getPaymentIcon(order.payment_method, 'h-6 w-6')}
            <span>¥{order.money.toFixed(2)}</span>
          </div>

          {renderStatusContent()}

          <div className='bg-muted/40 text-muted-foreground w-full space-y-1 rounded-lg px-3 py-2 text-xs'>
            <div className='flex items-center justify-between gap-2'>
              <span>{t('payment.sub2api.orderNo')}</span>
              <span className='font-mono text-[11px]'>{order.trade_no}</span>
            </div>
            {formattedExpiry && status === 'pending' && (
              <div className='flex items-center justify-between gap-2'>
                <span>{t('payment.sub2api.expiresAt')}</span>
                <span>{formattedExpiry}</span>
              </div>
            )}
          </div>
        </div>
      ) : null}
    </Dialog>
  )
}
