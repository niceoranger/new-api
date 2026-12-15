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
import { act, render, screen } from '@testing-library/react'
import { createInstance } from 'i18next'
import { I18nextProvider, initReactI18next } from 'react-i18next'
import { expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { Lottery } from '..'

it('displays server percentages including small odds and updates formatting with the interface language', async () => {
  const i18n = createInstance()
  await i18n
    .use(initReactI18next)
    .init({ lng: 'en', fallbackLng: false, resources: {} })
  const prizes = [
    { label: 'Rare', quota: 1000, probability_percent: 0.001 },
    { label: 'Common', quota: 20, probability_percent: 99.999 },
    { label: 'Excluded', quota: 0, probability_percent: 0 },
  ]
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: { success: true, data: url.endsWith('lottery') ? { prizes } : {} },
  }))
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={new QueryClient()}>
        <Lottery />
      </QueryClientProvider>
    </I18nextProvider>
  )
  await screen.findByText('Rare')
  expect(screen.getByText('99.999%')).toBeVisible()
  expect(screen.getByText('0%')).toBeVisible()
  for (const language of [
    'en',
    'zhCN',
    'zhTW',
    'ja',
    'fr',
    'ru',
    'vi',
    'invalid_locale',
  ]) {
    await act(() => i18n.changeLanguage(language))
    const odds = ['fr', 'ru', 'vi'].includes(language)
      ? /0,001\s*%/
      : /0\.001\s*%/
    expect(screen.getByText(odds)).toBeVisible()
  }
})
