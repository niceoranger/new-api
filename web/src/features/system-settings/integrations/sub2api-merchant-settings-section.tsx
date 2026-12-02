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
import { CheckCircle2, Info } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'

import {
  SettingsSwitchContent,
  SettingsSwitchItem,
} from '../components/settings-form-layout'

export type Sub2ApiMerchantSettingsValues = {
  Sub2ApiMerchantEnabled: boolean
  Sub2ApiMerchantBaseURL: string
  Sub2ApiMerchantID: string
  Sub2ApiMerchantSecret: string
  Sub2ApiMerchantAlipay: boolean
  Sub2ApiMerchantWxpay: boolean
  Sub2ApiMerchantMinTopUp: number
  Sub2ApiMerchantNotifyURL: string
  Sub2ApiMerchantReturnURL: string
}

type Sub2ApiMerchantSettingsSectionProps = {
  values: Sub2ApiMerchantSettingsValues
  secretConfigured?: boolean
  onValueChange: <K extends keyof Sub2ApiMerchantSettingsValues>(
    key: K,
    value: Sub2ApiMerchantSettingsValues[K]
  ) => void
}

export function Sub2ApiMerchantSettingsSection(
  props: Sub2ApiMerchantSettingsSectionProps
) {
  const { t } = useTranslation()

  const callbackHint =
    typeof window !== 'undefined'
      ? `${window.location.origin}/api/user/sub2api-merchant/notify`
      : '/api/user/sub2api-merchant/notify'

  return (
    <div className='space-y-6'>
      <div>
        <h3 className='text-lg font-medium'>
          {t('payment.sub2api.title')}
        </h3>
        <p className='text-muted-foreground text-sm'>
          {t('payment.sub2api.description')}
        </p>
      </div>

      <Alert>
        <Info className='h-4 w-4' />
        <AlertTitle>{t('payment.sub2api.guideTitle')}</AlertTitle>
        <AlertDescription className='space-y-1 text-xs'>
          <p>{t('payment.sub2api.guideBody')}</p>
          <p className='font-mono text-[11px] break-all'>
            {t('payment.sub2api.notifyEndpointLabel')}: {callbackHint}
          </p>
        </AlertDescription>
      </Alert>

      <SettingsSwitchItem>
        <SettingsSwitchContent>
          <Label className='text-sm font-medium'>
            {t('payment.sub2api.enableLabel')}
          </Label>
          <p className='text-muted-foreground text-xs'>
            {t('payment.sub2api.enableDesc')}
          </p>
        </SettingsSwitchContent>
        <Switch
          checked={props.values.Sub2ApiMerchantEnabled}
          onCheckedChange={(checked) =>
            props.onValueChange('Sub2ApiMerchantEnabled', checked)
          }
        />
      </SettingsSwitchItem>

      <div className='grid gap-6 md:grid-cols-2'>
        <div className='space-y-2'>
          <Label htmlFor='sub2api-merchant-base-url'>
            {t('payment.sub2api.baseUrlLabel')}
          </Label>
          <Input
            id='sub2api-merchant-base-url'
            type='url'
            placeholder='https://wende-ai.cn'
            value={props.values.Sub2ApiMerchantBaseURL}
            onChange={(e) =>
              props.onValueChange('Sub2ApiMerchantBaseURL', e.target.value)
            }
          />
          <p className='text-muted-foreground text-xs'>
            {t('payment.sub2api.baseUrlDesc')}
          </p>
        </div>

        <div className='space-y-2'>
          <Label htmlFor='sub2api-merchant-id'>
            {t('payment.sub2api.merchantIdLabel')}
          </Label>
          <Input
            id='sub2api-merchant-id'
            placeholder='newapi'
            value={props.values.Sub2ApiMerchantID}
            onChange={(e) =>
              props.onValueChange('Sub2ApiMerchantID', e.target.value)
            }
          />
          <p className='text-muted-foreground text-xs'>
            {t('payment.sub2api.merchantIdDesc')}
          </p>
        </div>

        <div className='space-y-2'>
          <div className='flex items-center justify-between gap-2'>
            <Label htmlFor='sub2api-merchant-secret'>
              {t('payment.sub2api.merchantSecretLabel')}
            </Label>
            {props.secretConfigured && (
              <span className='inline-flex items-center gap-1 text-xs font-medium text-emerald-600 dark:text-emerald-400'>
                <CheckCircle2 className='h-3.5 w-3.5' />
                {t('payment.sub2api.secretConfigured')}
              </span>
            )}
          </div>
          <Input
            id='sub2api-merchant-secret'
            type='password'
            autoComplete='new-password'
            placeholder={
              props.secretConfigured
                ? t('payment.sub2api.secretPlaceholderConfigured')
                : t('payment.sub2api.secretPlaceholder')
            }
            value={props.values.Sub2ApiMerchantSecret}
            onChange={(e) =>
              props.onValueChange('Sub2ApiMerchantSecret', e.target.value)
            }
          />
          <p className='text-muted-foreground text-xs'>
            {t('payment.sub2api.merchantSecretDesc')}
          </p>
        </div>

        <div className='space-y-2'>
          <Label htmlFor='sub2api-merchant-min-topup'>
            {t('payment.sub2api.minTopUpLabel')}
          </Label>
          <Input
            id='sub2api-merchant-min-topup'
            type='number'
            min={1}
            step={1}
            value={props.values.Sub2ApiMerchantMinTopUp}
            onChange={(e) => {
              const parsed = Number.parseInt(e.target.value, 10)
              props.onValueChange(
                'Sub2ApiMerchantMinTopUp',
                Number.isNaN(parsed) || parsed < 1 ? 1 : parsed
              )
            }}
          />
          <p className='text-muted-foreground text-xs'>
            {t('payment.sub2api.minTopUpDesc')}
          </p>
        </div>
      </div>

      <div className='grid gap-4 md:grid-cols-2'>
        <SettingsSwitchItem>
          <SettingsSwitchContent>
            <Label className='text-sm font-medium'>
              {t('payment.sub2api.alipayLabel')}
            </Label>
            <p className='text-muted-foreground text-xs'>
              {t('payment.sub2api.alipayDesc')}
            </p>
          </SettingsSwitchContent>
          <Switch
            checked={props.values.Sub2ApiMerchantAlipay}
            onCheckedChange={(checked) =>
              props.onValueChange('Sub2ApiMerchantAlipay', checked)
            }
          />
        </SettingsSwitchItem>

        <SettingsSwitchItem>
          <SettingsSwitchContent>
            <Label className='text-sm font-medium'>
              {t('payment.sub2api.wxpayLabel')}
            </Label>
            <p className='text-muted-foreground text-xs'>
              {t('payment.sub2api.wxpayDesc')}
            </p>
          </SettingsSwitchContent>
          <Switch
            checked={props.values.Sub2ApiMerchantWxpay}
            onCheckedChange={(checked) =>
              props.onValueChange('Sub2ApiMerchantWxpay', checked)
            }
          />
        </SettingsSwitchItem>
      </div>

      <div className='grid gap-6 md:grid-cols-2'>
        <div className='space-y-2'>
          <Label htmlFor='sub2api-merchant-notify-url'>
            {t('payment.sub2api.notifyUrlLabel')}
          </Label>
          <Input
            id='sub2api-merchant-notify-url'
            type='url'
            placeholder={callbackHint}
            value={props.values.Sub2ApiMerchantNotifyURL}
            onChange={(e) =>
              props.onValueChange('Sub2ApiMerchantNotifyURL', e.target.value)
            }
          />
          <p className='text-muted-foreground text-xs'>
            {t('payment.sub2api.notifyUrlDesc')}
          </p>
        </div>

        <div className='space-y-2'>
          <Label htmlFor='sub2api-merchant-return-url'>
            {t('payment.sub2api.returnUrlLabel')}
          </Label>
          <Input
            id='sub2api-merchant-return-url'
            type='url'
            placeholder='https://your-domain.com/wallet'
            value={props.values.Sub2ApiMerchantReturnURL}
            onChange={(e) =>
              props.onValueChange('Sub2ApiMerchantReturnURL', e.target.value)
            }
          />
          <p className='text-muted-foreground text-xs'>
            {t('payment.sub2api.returnUrlDesc')}
          </p>
        </div>
      </div>
    </div>
  )
}
