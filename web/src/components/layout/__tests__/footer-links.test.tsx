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
  client.setQueryData(STATUS_QUERY_KEY, {
    version: 'v1.0.0',
    icp_license: '沪ICP备2026000001号',
    psb_license: '沪公网安备31010102000001号',
    license_notice: 'Operator Entity Ltd.',
  })
  await renderFooter(HOME_COLUMNS)

  expect(screen.getByText('Product')).toBeVisible()
  expect(
    screen.getByText(
      'Acme Gateway · Unthrottled AI API gateway powering Codex and AI development.'
    )
  ).toBeVisible()
  expect(
    screen.getByRole('link', { name: '沪ICP备2026000001号' })
  ).toHaveAttribute('href', 'https://beian.miit.gov.cn/')
  expect(screen.getByText('Operator Entity Ltd.')).toBeVisible()
  expect(screen.getByRole('link', { name: 'Model List' })).toHaveAttribute(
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
  const anchors = screen.getAllByRole('link')
  for (const anchor of anchors) {
    const href = anchor.getAttribute('href') ?? ''
    expect(href).not.toMatch(
      /quantumnous|newapi\.pro|songquanpeng|midjourney-proxy|new-api-key-tool/i
    )
  }
  expect(screen.queryByText(/New API/i)).not.toBeInTheDocument()
})

test('custom footer HTML is sanitized and renders configured regulatory filings without upstream attribution', async () => {
  client.setQueryData(STATUS_QUERY_KEY, {
    version: 'v1.0.0',
    icp_license: '沪ICP备2026000001号',
    psb_license: '沪公网安备31010102000001号',
  })
  useSystemConfigStore.setState((state) => ({
    config: {
      ...state.config,
      footerHtml: '<p>Acme Cloud</p><script>window.__xss = true</script>',
    },
  }))

  const { container } = await renderFooter()

  expect(screen.getByText('Acme Cloud')).toBeVisible()
  expect(screen.getByText('沪ICP备2026000001号')).toBeVisible()
  expect(screen.getByText('沪公网安备31010102000001号')).toBeVisible()
  expect(container.querySelector('script')).toBeNull()
  expect(screen.queryByText(/New API/i)).not.toBeInTheDocument()
  expect(container.innerHTML).not.toMatch(/quantumnous|newapi\.pro/i)
})
