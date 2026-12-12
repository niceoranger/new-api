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
import { render, screen } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { DirectPayDialog } from '@/features/wallet/components/dialogs/direct-pay-dialog'
import type { DirectPayOrder } from '@/features/wallet/types'
import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'

const i18n = createInstance()

beforeEach(async () => {
  await i18n.use(initReactI18next).init({
    lng: 'zh',
    fallbackLng: false,
    nsSeparator: false,
    resources: { en, zh },
    interpolation: { escapeValue: false },
  })
  vi.spyOn(api, 'get').mockResolvedValue({
    data: { success: true, data: { trade_no: 'order-1', status: 'pending' } },
  })
})

afterEach(() => {
  vi.restoreAllMocks()
})

function renderWithQrCode(qrCode: string) {
  const order: DirectPayOrder = {
    trade_no: 'order-1',
    qr_code: qrCode,
    amount: 10,
    money: 71.5,
    payment_method: 'alipay_direct',
    status: 'pending',
  }
  render(
    <I18nextProvider i18n={i18n}>
      <DirectPayDialog order={order} onClose={vi.fn()} onPaid={vi.fn()} />
    </I18nextProvider>
  )
  // The QR code is the only image that is not a 24×24 icon.
  const code = screen
    .getAllByRole('img')
    .find((image) => image.getAttribute('viewBox') !== '0 0 24 24')
  if (!code) throw new Error('the QR code was not rendered')
  return code
}

it.each([
  { name: 'a short gateway code', length: 44, size: '216' },
  { name: 'a long payment link', length: 1202, size: '288' },
])('draws $name at $size px', ({ length, size }) => {
  const prefix = 'https://example.com/p?x='
  const code = renderWithQrCode(prefix + 'a'.repeat(length - prefix.length))
  expect(code.getAttribute('width')).toBe(size)
  expect(code.getAttribute('height')).toBe(size)
})
