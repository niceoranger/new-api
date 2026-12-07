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

export type WechatPaySettingsValues = {
  WechatPayEnabled: boolean
  WechatPayAppId: string
  WechatPayMchId: string
  WechatPaySerialNo: string
  WechatPayPrivateKey: string
  WechatPayApiV3Key: string
  WechatPayPublicKey: string
  WechatPayPublicKeyId: string
  WechatPayH5Enabled: boolean
  WechatPayNotifyUrl: string
}

/** Which write-only WeChat Pay secrets already have a stored value. */
export type WechatPaySecretConfigured = {
  privateKey: boolean
  apiV3Key: boolean
}

type WechatPaySettingsSectionProps = {
  values: WechatPaySettingsValues
  secretConfigured: WechatPaySecretConfigured
  onValueChange: <K extends keyof WechatPaySettingsValues>(
    key: K,
    value: WechatPaySettingsValues[K]
  ) => void
}

export function WechatPaySettingsSection(props: WechatPaySettingsSectionProps) {
  const { t } = useTranslation()
  const callbackHint = `${window.location.origin}${directPayNotifyPath('wechat')}`
  const { values, onValueChange } = props

  return (
    <div className='space-y-6'>
      <div>
        <h3 className='text-lg font-medium'>
          {t('payment.direct.wechatTitle')}
        </h3>
        <p className='text-muted-foreground text-sm'>
          {t('payment.direct.wechatDescription')}
        </p>
      </div>

      <Alert>
        <Info className='h-4 w-4' />
        <AlertTitle>{t('payment.direct.guideTitle')}</AlertTitle>
        <AlertDescription className='space-y-1 text-xs'>
          <p>{t('payment.direct.wechatGuideBody')}</p>
          <p className='font-mono text-[11px] break-all'>
            {t('payment.direct.notifyEndpointLabel')}: {callbackHint}
          </p>
        </AlertDescription>
      </Alert>

      <SettingsSwitchField
        controlId='wechat-pay-enabled'
        label={t('payment.direct.wechatEnableLabel')}
        description={t('payment.direct.wechatEnableDesc')}
        checked={values.WechatPayEnabled}
        onCheckedChange={(checked) =>
          onValueChange('WechatPayEnabled', checked)
        }
      />

      <SettingsFormGrid>
        <SettingsFormGridItem>
          <DirectPayField
            id='wechat-pay-app-id'
            label={t('payment.direct.wechatAppIdLabel')}
            description={t('payment.direct.wechatAppIdDesc')}
            value={values.WechatPayAppId}
            onChange={(value) => onValueChange('WechatPayAppId', value)}
          />
        </SettingsFormGridItem>
        <SettingsFormGridItem>
          <DirectPayField
            id='wechat-pay-mch-id'
            label={t('Merchant ID')}
            value={values.WechatPayMchId}
            onChange={(value) => onValueChange('WechatPayMchId', value)}
          />
        </SettingsFormGridItem>
        <SettingsFormGridItem span='full'>
          <DirectPayField
            id='wechat-pay-serial-no'
            label={t('payment.direct.serialNoLabel')}
            value={values.WechatPaySerialNo}
            onChange={(value) => onValueChange('WechatPaySerialNo', value)}
          />
        </SettingsFormGridItem>
        <SettingsFormGridItem span='full'>
          <DirectPaySecretField
            id='wechat-pay-private-key'
            label={t('payment.direct.merchantPrivateKeyLabel')}
            description={t('payment.direct.merchantPrivateKeyDesc')}
            configured={props.secretConfigured.privateKey}
            value={values.WechatPayPrivateKey}
            onChange={(value) => onValueChange('WechatPayPrivateKey', value)}
          />
        </SettingsFormGridItem>
        <SettingsFormGridItem span='full'>
          <DirectPaySecretField
            id='wechat-pay-api-v3-key'
            label={t('payment.direct.apiV3KeyLabel')}
            description={t('payment.direct.apiV3KeyDesc')}
            configured={props.secretConfigured.apiV3Key}
            masked
            value={values.WechatPayApiV3Key}
            onChange={(value) => onValueChange('WechatPayApiV3Key', value)}
          />
        </SettingsFormGridItem>
        <SettingsFormGridItem span='full'>
          <DirectPayField
            id='wechat-pay-public-key'
            textarea
            label={t('payment.direct.wechatPublicKeyLabel')}
            description={t('payment.direct.wechatPublicKeyDesc')}
            value={values.WechatPayPublicKey}
            onChange={(value) => onValueChange('WechatPayPublicKey', value)}
          />
        </SettingsFormGridItem>
        <SettingsFormGridItem>
          <DirectPayField
            id='wechat-pay-public-key-id'
            label={t('payment.direct.publicKeyIdLabel')}
            description={t('payment.direct.publicKeyIdDesc')}
            placeholder='PUB_KEY_ID_...'
            value={values.WechatPayPublicKeyId}
            onChange={(value) => onValueChange('WechatPayPublicKeyId', value)}
          />
        </SettingsFormGridItem>
      </SettingsFormGrid>

      <SettingsFormGrid>
        <SettingsFormGridItem span='full'>
          <SettingsSwitchField
            controlId='wechat-pay-h5-enabled'
            label={t('payment.direct.h5Label')}
            description={t('payment.direct.h5Desc')}
            checked={values.WechatPayH5Enabled}
            onCheckedChange={(checked) =>
              onValueChange('WechatPayH5Enabled', checked)
            }
          />
        </SettingsFormGridItem>
        <SettingsFormGridItem span='full'>
          <DirectPayField
            id='wechat-pay-notify-url'
            type='url'
            label={t('payment.direct.notifyUrlLabel')}
            description={t('payment.direct.wechatNotifyUrlDesc')}
            placeholder={callbackHint}
            value={values.WechatPayNotifyUrl}
            onChange={(value) => onValueChange('WechatPayNotifyUrl', value)}
          />
        </SettingsFormGridItem>
      </SettingsFormGrid>
    </div>
  )
}
