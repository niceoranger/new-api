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
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState, type ComponentProps } from 'react'
import { toast } from 'sonner'
import { afterEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { useSystemConfigStore } from '@/stores/system-config-store'

import { SettingsPageProvider } from '../../components/settings-page-context'
import { PaymentSettingsSection } from '../payment-settings-section'

type PaymentProps = ComponentProps<typeof PaymentSettingsSection>
type GatewayProps = Pick<
  PaymentProps,
  | 'alipayDefaultValues'
  | 'alipayPrivateKeyConfigured'
  | 'wechatPayDefaultValues'
  | 'wechatPaySecretConfigured'
>

const defaults: PaymentProps['defaultValues'] = {
  PayAddress: '',
  EpayId: '',
  EpayKey: '',
  EpaySignType: 'MD5',
  EpayMerchantPrivateKey: '',
  EpayPlatformPublicKey: '',
  Price: 7.3,
  MinTopUp: 1,
  DirectPayMinTopUp: 1,
  CustomCallbackAddress: '',
  PayMethods: '[]',
  AmountOptions: '[]',
  AmountDiscount: '{}',
  StripeApiSecret: '',
  StripeWebhookSecret: '',
  StripePriceId: '',
  StripeUnitPrice: 8,
  StripeMinTopUp: 1,
  StripePromotionCodesEnabled: false,
  CreemApiKey: '',
  CreemWebhookSecret: '',
  CreemTestMode: false,
  CreemProducts: '[]',
}

function PaymentFixture({
  defaultValues,
  ...props
}: GatewayProps & {
  defaultValues?: Partial<PaymentProps['defaultValues']>
}) {
  const [actions, setActions] = useState<HTMLDivElement | null>(null)
  return (
    <SettingsPageProvider actionsContainer={actions}>
      <div ref={setActions} />
      <PaymentSettingsSection
        defaultValues={{ ...defaults, ...defaultValues }}
        waffoDefaultValues={{
          WaffoEnabled: false,
          WaffoApiKey: '',
          WaffoPrivateKey: '',
          WaffoPublicCert: '',
          WaffoSandboxPublicCert: '',
          WaffoSandboxApiKey: '',
          WaffoSandboxPrivateKey: '',
          WaffoSandbox: false,
          WaffoMerchantId: '',
          WaffoCurrency: 'USD',
          WaffoUnitPrice: 1,
          WaffoMinTopUp: 1,
          WaffoNotifyUrl: '',
          WaffoReturnUrl: '',
          WaffoPayMethods: '[]',
        }}
        waffoPancakeDefaultValues={{
          WaffoPancakeMerchantID: '',
          WaffoPancakePrivateKey: '',
          WaffoPancakeReturnURL: '',
        }}
        complianceDefaults={{
          confirmed: true,
          termsVersion: 'v1',
          confirmedAt: 1,
          confirmedBy: 1,
        }}
        {...props}
      />
    </SettingsPageProvider>
  )
}

async function openGatewayTab(
  tabName: 'Alipay' | 'WeChat Pay',
  props: GatewayProps = {}
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <PaymentFixture {...props} />
    </QueryClientProvider>
  )
  const user = userEvent.setup()
  await user.click(screen.getByRole('tab', { name: tabName }))
  return user
}

// The test i18n bundle is empty, so t() returns its key: elements are
// located by the translation key that names them.
/** The option updates the save button sent, in order. */
const savedOptionUpdates = () =>
  request.mock.calls.map((call: unknown[]) => call[1] as OptionUpdate)

type OptionUpdate = { key: string; value: string | boolean }

let request: ReturnType<typeof vi.spyOn>
let errorToast: ReturnType<typeof vi.spyOn>

afterEach(() => vi.restoreAllMocks())

async function saveSettings(user: ReturnType<typeof userEvent.setup>) {
  await user.click(screen.getByRole('button', { name: 'Save all settings' }))
}

describe('official gateway settings', () => {
  it('refuses to enable Alipay without credentials and saves nothing', async () => {
    request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    errorToast = vi.spyOn(toast, 'error')
    const user = await openGatewayTab('Alipay')
    await user.click(
      screen.getByRole('switch', { name: 'payment.direct.alipayEnableLabel' })
    )
    await saveSettings(user)

    await waitFor(() => expect(errorToast).toHaveBeenCalledTimes(1))
    expect(errorToast).toHaveBeenCalledWith(
      'payment.direct.alipayMissingCredentials'
    )
    expect(request).not.toHaveBeenCalled()
  })

  it('saves Alipay credentials before the enabled switch', async () => {
    request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = await openGatewayTab('Alipay')
    await user.type(
      screen.getByLabelText('payment.direct.alipayAppIdLabel'),
      '2021000000000001'
    )
    await user.type(
      screen.getByRole('textbox', {
        name: 'payment.direct.alipayPrivateKeyLabel',
      }),
      'app-private-key'
    )
    await user.type(
      screen.getByRole('textbox', {
        name: 'payment.direct.alipayPublicKeyLabel',
      }),
      'alipay-public-key'
    )
    await user.click(
      screen.getByRole('switch', { name: 'payment.direct.alipayEnableLabel' })
    )
    await saveSettings(user)

    await waitFor(() => expect(request).toHaveBeenCalledTimes(4))
    expect(savedOptionUpdates()).toEqual([
      { key: 'payment_setting.alipay_private_key', value: 'app-private-key' },
      { key: 'payment_setting.alipay_app_id', value: '2021000000000001' },
      { key: 'payment_setting.alipay_public_key', value: 'alipay-public-key' },
      { key: 'payment_setting.alipay_enabled', value: true },
    ])
  })

  it('keeps a stored Alipay secret when its field stays empty', async () => {
    request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    const user = await openGatewayTab('Alipay', {
      alipayPrivateKeyConfigured: true,
      alipayDefaultValues: {
        AlipayEnabled: false,
        AlipayAppId: '2021000000000001',
        AlipayPrivateKey: '',
        AlipayPublicKey: 'saved-alipay-public-key',
        AlipayAppCert: '',
        AlipayPublicCert: '',
        AlipayRootCert: '',
        AlipaySandbox: false,
        AlipayWapEnabled: true,
        AlipayNotifyUrl: '',
        AlipayReturnUrl: '',
      },
    })
    // The console never receives the stored value, only the fact that it exists.
    expect(
      screen.getByRole('textbox', {
        name: 'payment.direct.alipayPrivateKeyLabel',
      })
    ).toHaveValue('')
    expect(screen.getByText('payment.direct.secretConfigured')).toBeVisible()

    await user.click(
      screen.getByRole('switch', { name: 'payment.direct.alipayEnableLabel' })
    )
    await saveSettings(user)

    await waitFor(() => expect(request).toHaveBeenCalledTimes(1))
    expect(savedOptionUpdates()).toEqual([
      { key: 'payment_setting.alipay_enabled', value: true },
    ])
  })

  it('refuses to enable WeChat Pay until the merchant credentials are complete', async () => {
    request = vi
      .spyOn(api, 'put')
      .mockResolvedValue({ data: { success: true } })
    errorToast = vi.spyOn(toast, 'error')
    const user = await openGatewayTab('WeChat Pay')
    await user.click(
      screen.getByRole('switch', { name: 'payment.direct.wechatEnableLabel' })
    )
    await saveSettings(user)

    await waitFor(() => expect(errorToast).toHaveBeenCalledTimes(1))
    expect(errorToast).toHaveBeenCalledWith(
      'payment.direct.wechatMissingCredentials'
    )
    expect(request).not.toHaveBeenCalled()
  })
})

describe('unit of top-up amounts', () => {
  const pricedAmounts: Partial<PaymentProps['defaultValues']> = {
    AmountOptions: '[10, 20]',
    AmountDiscount: '{"100":0.9}',
  }

  function showConsoleIn(quotaDisplayType: 'USD' | 'CNY') {
    const previous = useSystemConfigStore.getState().config
    useSystemConfigStore.setState({
      config: {
        ...previous,
        currency: { ...previous.currency, quotaDisplayType },
      },
    })
    return () => useSystemConfigStore.setState({ config: previous })
  }

  function renderGeneralTab() {
    render(
      <QueryClientProvider
        client={
          new QueryClient({
            defaultOptions: {
              queries: { retry: false },
              mutations: { retry: false },
            },
          })
        }
      >
        <PaymentFixture defaultValues={pricedAmounts} />
      </QueryClientProvider>
    )
  }

  it('names the minimum, the presets and the discounts in USD units by default', () => {
    const restore = showConsoleIn('USD')
    try {
      renderGeneralTab()

      expect(screen.getByLabelText('Minimum top-up (USD)')).toBeInTheDocument()
      expect(
        screen.getByLabelText('payment.direct.minTopUpLabel')
      ).toBeInTheDocument()
      expect(screen.getByText('$10')).toBeInTheDocument()
      expect(screen.getAllByText('$100').length).toBeGreaterThan(0)
      expect(screen.queryByText('¥10')).not.toBeInTheDocument()
    } finally {
      restore()
    }
  })

  it('shows the top-up price as the fixed 1 without an input to change it', () => {
    const restore = showConsoleIn('USD')
    try {
      renderGeneralTab()

      const price = screen.getByLabelText('Price (local currency / USD)')
      expect(price).toBeDisabled()
      expect(price).toHaveValue(1)
      expect(
        screen.getByText('Fixed at 1: ¥1 bills the same as $1 on this site')
      ).toBeInTheDocument()
    } finally {
      restore()
    }
  })

  it('names the minimum, the presets and the discounts in CNY on a console that shows money in CNY', async () => {
    const restore = showConsoleIn('CNY')
    try {
      renderGeneralTab()

      expect(screen.getByLabelText('Minimum top-up (CNY)')).toBeInTheDocument()
      expect(
        screen.getByText('Smallest CNY amount users can recharge (Epay)')
      ).toBeInTheDocument()
      expect(
        screen.getByLabelText('payment.direct.minTopUpLabelCny')
      ).toBeInTheDocument()
      expect(screen.getByText('¥10')).toBeInTheDocument()
      expect(
        screen.getByRole('button', { name: 'Remove ¥10' })
      ).toBeInTheDocument()
      expect(screen.getAllByText('¥100').length).toBeGreaterThan(0)
      expect(screen.queryByText('$10')).not.toBeInTheDocument()

      // The discount tier names its recharge amount in CNY as well
      await userEvent
        .setup()
        .click(screen.getByRole('button', { name: 'Add discount tier' }))
      expect(await screen.findByText('Recharge Amount (CNY)')).toBeVisible()
    } finally {
      restore()
    }
  })
})
