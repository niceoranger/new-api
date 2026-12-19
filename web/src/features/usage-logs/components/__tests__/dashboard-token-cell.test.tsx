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
import { act, render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { expect, it } from 'vitest'

import { usageLogSchema } from '../../data/schema'
import { DashboardTokenCell } from '../dashboard-token-cell'

const log = usageLogSchema.parse({
  id: 1,
  user_id: 2,
  created_at: 1788840000,
  type: 2,
  content: '',
  prompt_tokens: 20,
  completion_tokens: 8,
})

it('adds separately reported Anthropic cache reads and writes to the input denominator only once', async () => {
  const user = userEvent.setup()
  render(
    <DashboardTokenCell
      log={log}
      other={{
        usage_semantic: 'anthropic',
        cache_tokens: 60,
        cache_write_tokens: 20,
        cache_creation_tokens: 20,
        cache_creation_tokens_5m: 12,
        cache_creation_tokens_1h: 8,
      }}
    />
  )
  const trigger = screen.getByRole('button', {
    name: /Uncached input 20, Output 8/,
  })
  expect(within(trigger).getByText('60.0%')).toBeVisible()
  await user.click(trigger)
  const dialog = await screen.findByRole('dialog')
  expect(within(dialog).getByText('100')).toBeVisible()
  expect(within(dialog).queryByText(/Overlapping/)).not.toBeInTheDocument()
})

it('caps overlapping reads and legacy split writes at total input without hiding the raw counts', async () => {
  const user = userEvent.setup()
  render(
    <DashboardTokenCell
      log={log}
      other={{
        cache_tokens: 18,
        cache_creation_tokens_5m: 4,
        cache_creation_tokens_1h: 9,
      }}
    />
  )
  const trigger = screen.getByRole('button', {
    name: /Uncached input 0, Output 8/,
  })
  expect(within(trigger).getByText('90.0%')).toBeVisible()
  await user.click(trigger)
  const dialog = await screen.findByRole('dialog')
  expect(within(dialog).getByText('18')).toBeVisible()
  expect(within(dialog).getByText('13')).toBeVisible()
  expect(within(dialog).getByText(/Overlapping cache reads/)).toBeVisible()
})

it('prefers the reported input total and does not display an impossible cache hit rate', () => {
  const { rerender } = render(
    <DashboardTokenCell
      log={log}
      other={{ input_tokens_total: 80, cache_tokens: 60 }}
    />
  )
  expect(screen.getByText('75.0%')).toBeVisible()
  expect(screen.getByText('20')).toBeVisible()
  rerender(<DashboardTokenCell log={log} other={{ cache_tokens: 60 }} />)
  expect(screen.queryByText(/%/)).not.toBeInTheDocument()
  expect(screen.getByText('60')).toBeVisible()
})

it('rounds cache hit rate to one decimal place', () => {
  render(
    <DashboardTokenCell
      log={{ ...log, prompt_tokens: 300 }}
      other={{ cache_tokens: 200 }}
    />
  )
  expect(screen.getByText('66.7%')).toBeVisible()
})

it('updates full counts when the interface language changes and keeps compact cache units stable', async () => {
  const i18n = createInstance()
  const languages = [
    ['zhCN', '12,345'],
    ['zhTW', '12,345'],
    ['fr', '12\u202f345'],
    ['ja', '12,345'],
    ['ru', '12\u00a0345'],
    ['vi', '12.345'],
    ['invalid_locale', '12,345'],
    ['en', '12,345'],
  ]
  await i18n.init({
    lng: 'en',
    resources: Object.fromEntries(
      languages.map(([code]) => [code, { translation: { Output: 'Output' } }])
    ),
  })
  render(
    <I18nextProvider i18n={i18n}>
      <DashboardTokenCell
        log={{ ...log, prompt_tokens: 13645 }}
        other={{ cache_tokens: 1300 }}
      />
    </I18nextProvider>
  )
  for (const [language, count] of languages) {
    await act(() => i18n.changeLanguage(language))
    expect(screen.getByRole('button')).toHaveAccessibleName(
      expect.stringContaining(count)
    )
    expect(screen.getByText('1.3K')).toBeVisible()
  }
})
