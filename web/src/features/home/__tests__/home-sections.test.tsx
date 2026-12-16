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
import type { QueryClient } from '@tanstack/react-query'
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
*/ import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, expect, test } from 'vitest'

import { HomeSections } from '@/features/home'
import { STATUS_QUERY_KEY } from '@/lib/status-query'

import {
  createHomeTestClient,
  LOGO,
  renderWithRouter,
  setupHomeTestEnvironment,
} from './test-environment'

setupHomeTestEnvironment()

let client: QueryClient

beforeEach(() => {
  client = createHomeTestClient()
})

test('renders the branded sections in page order with their navigation anchors', async () => {
  await renderWithRouter(<HomeSections />, { client })

  const main = screen.getByRole('main')
  const anchored = Array.from(
    main.querySelectorAll('section[id], [id="integration"]'),
    (element) => element.id
  )
  expect(anchored).toEqual([
    'top',
    'observatory',
    'advantages',
    'services',
    'integration',
    'pricing',
    'faq',
  ])
  expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent(
    'Acme Gateway is built on'
  )
  expect(screen.getByRole('heading', { level: 1 })).toHaveTextContent(
    'No downgrade'
  )
  expect(
    screen.getByRole('heading', { name: /Why choose\s*no-downgrade AI\?/ })
  ).toBeVisible()
  expect(
    screen.getByRole('heading', {
      name: /No downgrade,\s*visible item by item\./,
    })
  ).toBeVisible()
})

test('the hero plan count follows the published groups', async () => {
  await renderWithRouter(<HomeSections />, { client })

  const planMetric = screen.getByText('no-downgrade plans')
  expect(planMetric.previousElementSibling).toHaveTextContent('3')
  expect(screen.getByText('Multi-channel')).toBeVisible()
})

test('uses the configured site logo for the hero art, launch rider and closing banner', async () => {
  await renderWithRouter(<HomeSections />, { client })

  const logos = document.querySelectorAll(`img[src="${LOGO}"]`)
  expect(logos).toHaveLength(3)
})

test('hero and closing CTAs lead visitors to sign-up and signed-in users to the dashboard', async () => {
  const visitorView = await renderWithRouter(
    <HomeSections isAuthenticated={false} />,
    {
      client,
    }
  )
  // Buttons rendered through <Link> keep role="button" (Base UI) while carrying the href
  expect(
    screen.getByRole('button', { name: /Start at full power/ })
  ).toHaveAttribute('href', '/sign-up')
  expect(screen.getByRole('button', { name: /Get started/ })).toHaveAttribute(
    'href',
    '/sign-up'
  )
  visitorView.unmount()

  await renderWithRouter(<HomeSections isAuthenticated />, { client })
  expect(
    screen.getByRole('button', { name: /Start at full power/ })
  ).toHaveAttribute('href', '/dashboard')
  expect(screen.getByRole('button', { name: /Get started/ })).toHaveAttribute(
    'href',
    '/dashboard'
  )
})

test('uses the public API origin in both the FAQ and copied snippets while navigation stays on the site', async () => {
  const user = userEvent.setup()
  client.setQueryData(STATUS_QUERY_KEY, {
    public_api_base_url: 'https://api.example.com/',
    server_address: 'https://site.example.com',
  })
  await renderWithRouter(<HomeSections />, { client })
  await user.click(
    screen.getByRole('button', { name: /How do I connect Codex/ })
  )
  expect(
    screen.getByText(/base URL is https:\/\/api\.example\.com\/v1/)
  ).toBeVisible()
  expect(
    screen.getByRole('link', { name: 'View API examples' })
  ).toHaveAttribute('href', '#integration')
  await user.click(screen.getByRole('button', { name: /Quick start examples/ }))
  await user.click(screen.getByRole('tab', { name: 'cURL' }))
  const command = 'curl https://api.example.com/v1/chat/completions'
  expect(screen.getByRole('tabpanel')).toHaveTextContent(command)
  await user.click(screen.getByRole('button', { name: 'Copy to clipboard' }))
  expect(await navigator.clipboard.readText()).toContain(command)
})

test('FAQ reveals an answer on request, names this deployment and deep-links Codex setup to the samples', async () => {
  const user = userEvent.setup()
  await renderWithRouter(<HomeSections />, { client })

  const question = screen.getByRole('button', {
    name: 'How do I connect Codex to Acme Gateway?',
  })
  expect(question).toHaveAttribute('aria-expanded', 'false')
  expect(
    screen.queryByRole('link', { name: 'View API examples' })
  ).not.toBeInTheDocument()

  await user.click(question)

  expect(question).toHaveAttribute('aria-expanded', 'true')
  expect(
    screen.getByRole('link', { name: 'View API examples' })
  ).toHaveAttribute('href', '#integration')
  // The answer shows this deployment's own OpenAI-compatible base URL
  expect(
    screen.getByText(/base URL is http:\/\/localhost:3000\/v1/)
  ).toBeVisible()
})
