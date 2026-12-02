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
import { Info } from 'lucide-react'
import { useTranslation } from 'react-i18next'

import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'

import {
  SettingsFormGrid,
  SettingsFormGridItem,
  SettingsSwitchField,
} from '../components/settings-form-layout'
import { DirectPayField, DirectPaySecretField } from './direct-pay-field'
import { directPayNotifyPath } from './utils'

export type AlipaySettingsValues = {
  AlipayEnabled: boolean
  AlipayAppId: string
  AlipayPrivateKey: string
  AlipayPublicKey: string
  AlipayAppCert: string
  AlipayPublicCert: string
  AlipayRootCert: string
  AlipaySandbox: boolean
  AlipayWapEnabled: boolean
  AlipayNotifyUrl: string
  AlipayReturnUrl: string
}

type AlipaySettingsSectionProps = {
  values: AlipaySettingsValues
  privateKeyConfigured: boolean
  onValueChange: <K extends keyof AlipaySettingsValues>(
    key: K,
    value: AlipaySettingsValues[K]
  ) => void
}

export function AlipaySettingsSection(props: AlipaySettingsSectionProps) {
  const { t } = useTranslation()
  const callbackHint = `${window.location.origin}${directPayNotifyPath('alipay')}`
  const { values, onValueChange } = props

  return (
    <div className='space-y-6'>
      <div>
        <h3 className='text-lg font-medium'>
          {t('payment.direct.alipayTitle')}
        </h3>
        <p className='text-muted-foreground text-sm'>
          {t('payment.direct.alipayDescription')}
        </p>
      </div>

      <Alert>
        <Info className='h-4 w-4' />
        <AlertTitle>{t('payment.direct.guideTitle')}</AlertTitle>
        <AlertDescription className='space-y-1 text-xs'>
          <p>{t('payment.direct.alipayGuideBody')}</p>
          <p className='font-mono text-[11px] break-all'>
            {t('payment.direct.notifyEndpointLabel')}: {callbackHint}
          </p>
        </AlertDescription>
      </Alert>

      <SettingsSwitchField
        controlId='alipay-enabled'
        label={t('payment.direct.alipayEnableLabel')}
        description={t('payment.direct.alipayEnableDesc')}
        checked={values.AlipayEnabled}
        onCheckedChange={(checked) => onValueChange('AlipayEnabled', checked)}
      />

      <SettingsFormGrid>
        <SettingsFormGridItem span='full'>
          <DirectPayField
            id='alipay-app-id'
            label={t('payment.direct.alipayAppIdLabel')}
            description={t('payment.direct.alipayAppIdDesc')}
            value={values.AlipayAppId}
            onChange={(value) => onValueChange('AlipayAppId', value)}
          />
        </SettingsFormGridItem>
        <SettingsFormGridItem span='full'>
          <DirectPaySecretField
            id='alipay-private-key'
            label={t('payment.direct.alipayPrivateKeyLabel')}
            description={t('payment.direct.alipayPrivateKeyDesc')}
            configured={props.privateKeyConfigured}
            value={values.AlipayPrivateKey}
            onChange={(value) => onValueChange('AlipayPrivateKey', value)}
          />
        </SettingsFormGridItem>
        <SettingsFormGridItem span='full'>
          <DirectPayField
            id='alipay-public-key'
            textarea
            label={t('payment.direct.alipayPublicKeyLabel')}
            description={t('payment.direct.alipayPublicKeyDesc')}
            value={values.AlipayPublicKey}
            onChange={(value) => onValueChange('AlipayPublicKey', value)}
          />
        </SettingsFormGridItem>
      </SettingsFormGrid>

      <div className='space-y-4'>
        <div>
          <h4 className='text-sm font-medium'>
            {t('payment.direct.alipayCertModeTitle')}
          </h4>
          <p className='text-muted-foreground text-xs'>
            {t('payment.direct.alipayCertModeDesc')}
          </p>
        </div>
        <SettingsFormGrid>
          <SettingsFormGridItem span='full'>
            <DirectPayField
              id='alipay-app-cert'
              textarea
              label={t('payment.direct.appCertLabel')}
              value={values.AlipayAppCert}
              onChange={(value) => onValueChange('AlipayAppCert', value)}
            />
          </SettingsFormGridItem>
          <SettingsFormGridItem span='full'>
            <DirectPayField
              id='alipay-public-cert'
              textarea
              label={t('payment.direct.alipayCertLabel')}
              value={values.AlipayPublicCert}
              onChange={(value) => onValueChange('AlipayPublicCert', value)}
            />
          </SettingsFormGridItem>
          <SettingsFormGridItem span='full'>
            <DirectPayField
              id='alipay-root-cert'
              textarea
              label={t('payment.direct.rootCertLabel')}
              value={values.AlipayRootCert}
              onChange={(value) => onValueChange('AlipayRootCert', value)}
            />
          </SettingsFormGridItem>
        </SettingsFormGrid>
      </div>

      <SettingsFormGrid>
        <SettingsFormGridItem span='full'>
          <SettingsSwitchField
            controlId='alipay-sandbox'
            label={t('Sandbox')}
            description={t('payment.direct.sandboxDesc')}
            checked={values.AlipaySandbox}
            onCheckedChange={(checked) =>
              onValueChange('AlipaySandbox', checked)
            }
          />
        </SettingsFormGridItem>
        <SettingsFormGridItem span='full'>
          <SettingsSwitchField
            controlId='alipay-wap-enabled'
            label={t('payment.direct.alipayWapLabel')}
            description={t('payment.direct.alipayWapDesc')}
            checked={values.AlipayWapEnabled}
            onCheckedChange={(checked) =>
              onValueChange('AlipayWapEnabled', checked)
            }
          />
        </SettingsFormGridItem>
        <SettingsFormGridItem>
          <DirectPayField
            id='alipay-notify-url'
            type='url'
            label={t('payment.direct.notifyUrlLabel')}
            description={t('payment.direct.alipayNotifyUrlDesc')}
            placeholder={callbackHint}
            value={values.AlipayNotifyUrl}
            onChange={(value) => onValueChange('AlipayNotifyUrl', value)}
          />
        </SettingsFormGridItem>
        <SettingsFormGridItem>
          <DirectPayField
            id='alipay-return-url'
            type='url'
            label={t('payment.direct.returnUrlLabel')}
            description={t('payment.direct.returnUrlDesc')}
            placeholder='https://your-domain.com/wallet'
            value={values.AlipayReturnUrl}
            onChange={(value) => onValueChange('AlipayReturnUrl', value)}
          />
        </SettingsFormGridItem>
      </SettingsFormGrid>
    </div>
  )
}
