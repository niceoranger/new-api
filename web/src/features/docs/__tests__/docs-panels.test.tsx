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
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { useState } from 'react'
import { beforeAll, expect, test } from 'vitest'

import {
  createHomeTestClient,
  renderWithRouter,
} from '@/features/home/__tests__/test-environment'
import enTranslations from '@/i18n/locales/en.json'
import { STATUS_QUERY_KEY } from '@/lib/status-query'

import { Docs } from '..'
import { FaqPanel } from '../components/faq-panel'
import { GuidePanel } from '../components/guide-panel'
import { buildGuides, getFaqItems } from '../content'

const BASE = 'https://api.example.com'

beforeAll(async () => {
  await i18next.init({
    lng: 'en',
    fallbackLng: 'en',
    nsSeparator: false,
    interpolation: { escapeValue: false },
    resources: { en: { translation: enTranslations.translation } },
  })
})

function GuideHarness(props: { modelOptions?: string[] }) {
  const [activeKey, setActiveKey] = useState('claude-code')
  const [model, setModel] = useState('')
  const guides = buildGuides({
    base: BASE,
    model: model || 'demo-model',
    site: 'Acme',
  })

  return (
    <GuidePanel
      guides={guides}
      activeKey={activeKey}
      onSelect={setActiveKey}
      model={model}
      onModelChange={setModel}
      modelOptions={props.modelOptions ?? []}
      baseUrl={BASE}
    />
  )
}

test('the public API root drives the docs header and Codex instructions independently of the site', async ({
  onTestFinished,
}) => {
  const user = userEvent.setup()
  const client = createHomeTestClient()
  onTestFinished(() => client.clear())
  client.setQueryData(STATUS_QUERY_KEY, {
    server_address: 'https://console.example.com',
    public_api_base_url: `${BASE}/`,
  })
  await renderWithRouter(<Docs />, { client })
  expect(
    screen.getByText(/Base URL: https:\/\/api\.example\.com$/i)
  ).toBeVisible()
  await user.click(screen.getByRole('button', { name: /Codex/ }))
  expect(
    screen.getAllByText(/base_url = "https:\/\/api\.example\.com\/v1"/).length
  ).toBeGreaterThan(0)
})

test('the client chips switch the rendered guide and its code sample', async () => {
  const user = userEvent.setup()
  render(<GuideHarness />)

  // Claude Code is selected first: its config sample sets ANTHROPIC_BASE_URL
  // (the notes mention it too, hence getAllByText)
  expect(screen.getAllByText(/ANTHROPIC_BASE_URL/).length).toBeGreaterThan(0)

  await user.click(screen.getByRole('button', { name: /Codex/ }))

  expect(screen.getByRole('button', { name: /Codex/ })).toHaveAttribute(
    'aria-pressed',
    'true'
  )
  expect(screen.queryByText(/ANTHROPIC_BASE_URL/)).not.toBeInTheDocument()
  expect(screen.getAllByText(/wire_api = "responses"/).length).toBeGreaterThan(
    0
  )
})

test('a published model list becomes a selector and drives the samples', async () => {
  const user = userEvent.setup()
  render(<GuideHarness modelOptions={['gpt-4o-mini', 'qwen-max']} />)

  const picker = screen.getByRole('combobox', { name: 'Example model' })
  expect(picker).toHaveValue('gpt-4o-mini')

  await user.selectOptions(picker, 'qwen-max')

  expect(screen.getAllByText(/qwen-max/).length).toBeGreaterThan(0)
  expect(screen.queryByText(/"gpt-4o-mini"/)).not.toBeInTheDocument()
})

test('without published models the example model is free text with a placeholder', () => {
  render(<GuideHarness />)

  expect(
    screen.getByRole('textbox', { name: 'Example model' })
  ).toHaveAttribute('placeholder', 'YOUR_MODEL_ID')
})

test('FAQ search and category filters narrow the list and can end up empty', async () => {
  const user = userEvent.setup()
  render(<FaqPanel />)

  expect(screen.getByRole('button', { name: /429 \/ 5xx/ })).toBeVisible()
  expect(
    screen.getByRole('button', { name: /insufficient balance/i })
  ).toBeVisible()

  const search = screen.getByRole('textbox', { name: 'Search questions' })
  await user.type(search, '429')
  expect(
    screen.queryByRole('button', { name: /insufficient balance/i })
  ).not.toBeInTheDocument()

  await user.type(search, 'zzz-no-match')
  expect(screen.getByText('No matching questions')).toBeVisible()

  await user.clear(search)
  await user.click(screen.getByRole('button', { name: 'Billing' }))
  expect(
    screen.queryByRole('button', { name: /429 \/ 5xx/ })
  ).not.toBeInTheDocument()
  expect(
    screen.getByRole('button', { name: /insufficient balance/i })
  ).toBeVisible()

  // Chinese locales continue to receive the Chinese guides and FAQ copy
  expect(
    getFaqItems('zhCN').some((item) => item.q.includes('提示余额不足'))
  ).toBe(true)
  expect(
    buildGuides({
      base: BASE,
      model: 'demo-model',
      site: 'Acme',
      locale: 'zhCN',
    })[0]?.intro
  ).toContain('本站原生支持')
})
