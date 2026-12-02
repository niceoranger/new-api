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
import { QueryClientProvider, type QueryClient } from '@tanstack/react-query'
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { beforeAll, beforeEach, expect, test } from 'vitest'

import enTranslations from '@/i18n/locales/en.json'
import { createAppQueryClient } from '@/lib/query-client'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import {
  DEFAULT_CURRENCY_CONFIG,
  useSystemConfigStore,
} from '@/stores/system-config-store'

import { Footer } from '../components/footer'

const HOME_COLUMNS = [
  {
    title: 'home.footer.product',
    links: [
      { text: 'home.footer.models', href: '/pricing' },
      { text: 'home.footer.plans', href: '#pricing' },
      { text: 'home.footer.guide', href: 'https://docs.example.com' },
    ],
  },
]

let client: QueryClient

beforeAll(() => {
  i18next.addResourceBundle(
    'en',
    'translation',
    enTranslations.translation,
    true,
    true
  )
})

beforeEach(() => {
  localStorage.clear()
  client = createAppQueryClient()
  client.setQueryData(STATUS_QUERY_KEY, { version: 'v1.0.0' })
  useSystemConfigStore.setState({
    config: {
      systemName: 'Acme Gateway',
      logo: '/acme-logo.png',
      demoSiteEnabled: false,
      currency: { ...DEFAULT_CURRENCY_CONFIG },
    },
    loading: false,
    loadedLogoUrl: '/acme-logo.png',
  })
})

async function renderFooter(columns?: typeof HOME_COLUMNS) {
  const root = createRootRoute({
    component: () => (
      <QueryClientProvider client={client}>
        <Footer columns={columns} />
      </QueryClientProvider>
    ),
  })
  const children = ['/pricing', '/about'].map((path) =>
    createRoute({ getParentRoute: () => root, path, component: () => null })
  )
  const router = createRouter({
    routeTree: root.addChildren(children),
    history: createMemoryHistory({ initialEntries: ['/'] }),
  })
  await router.load()
  return render(<RouterProvider router={router} />)
}

test('columns passed by a page render outside demo mode and keep # links as native anchors', async () => {
  const user = userEvent.setup()
  await renderFooter(HOME_COLUMNS)

  expect(screen.getByText('Product')).toBeVisible()
  expect(screen.getByRole('link', { name: 'Model plaza' })).toHaveAttribute(
    'href',
    '/pricing'
  )
  expect(screen.getByRole('link', { name: 'Getting started' })).toHaveAttribute(
    'target',
    '_blank'
  )

  const anchor = screen.getByRole('link', { name: 'No-downgrade plans' })
  await user.click(anchor)
  expect(window.location.hash).toBe('#pricing')
})

test('without explicit columns, the project link columns only appear in demo-site mode', async () => {
  const plainView = await renderFooter()
  expect(screen.queryByText('Documentation')).not.toBeInTheDocument()
  plainView.unmount()

  useSystemConfigStore.setState((state) => ({
    config: { ...state.config, demoSiteEnabled: true },
  }))
  await renderFooter()

  expect(screen.getByText('Documentation')).toBeVisible()
})
