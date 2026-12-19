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
import {
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  Outlet,
  RouterProvider,
} from '@tanstack/react-router'
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { ModelDetails } from '../components/model-details'
import { Pricing } from '../index'
import type { PricingModel } from '../types'

// The detail tabs draw charts; only the page shell and navigation are under test.
vi.mock('@visactor/react-vchart', () => ({ VChart: vi.fn(() => null) }))
vi.mock('@visactor/vchart', () => ({
  ThemeManager: { setCurrentTheme: vi.fn() },
}))

const ALPHA = 'alpha-chat'
const BETA = 'beta-vision'

function pricingModel(id: number, modelName: string): PricingModel {
  return {
    id,
    model_name: modelName,
    quota_type: 0,
    model_ratio: 1,
    completion_ratio: 1,
    enable_groups: ['default'],
    group_ratio: { default: 1 },
  }
}

const STATUS = { version: 'v1.0.0', price: 1, usd_exchange_rate: 7 }

function catalogData() {
  return {
    success: true,
    data: [
      {
        ...pricingModel(1, ALPHA),
        vendor_id: 1,
        supported_endpoint_types: ['openai-response', 'anthropic'],
        tags: 'Fast,fast',
      },
      {
        ...pricingModel(2, BETA),
        vendor_id: 2,
        supported_endpoint_types: ['image-generation', 'openai'],
        tags: 'Vision',
      },
    ],
    vendors: [
      { id: 1, name: 'Vendor A' },
      { id: 2, name: 'Vendor B' },
    ],
    group_ratio: { default: 1 },
    usable_group: { default: 'Pay as you go' },
    supported_endpoint: {},
    auto_groups: [],
  }
}

/** Answers the requests the pages make beyond the seeded queries. */
function stubResponse(url: string) {
  if (url === '/api/status') return STATUS
  // `/api/pricing` is only requested without seeded catalog data; keep it
  // pending so the page stays in its loading state.
  return new Promise(() => {})
}

/**
 * Renders a console route. `catalog` is left out to keep the pricing query
 * pending, which is how the page looks on a cold load.
 */
async function renderAt(path: string, options: { catalog: boolean }) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(['status'], STATUS)
  if (options.catalog) client.setQueryData(['pricing'], catalogData())

  // Same ids and paths as `routeTree.gen.ts` generates for the two files
  // under `routes/pricing/`: siblings of the root route, not of each other.
  const rootRoute = createRootRoute({
    component: () => (
      <QueryClientProvider client={client}>
        <Outlet />
      </QueryClientProvider>
    ),
  })
  const listRoute = createRoute({
    getParentRoute: () => rootRoute,
    path: '/pricing/',
    component: Pricing,
  })
  const detailRoute = createRoute({
    getParentRoute: () => rootRoute,
    path: 'pricing/$modelId/',
    component: ModelDetails,
  })
  const router = createRouter({
    routeTree: rootRoute.addChildren([listRoute, detailRoute]),
    history: createMemoryHistory({ initialEntries: [path] }),
  })
  await router.load()
  render(<RouterProvider router={router} />)
  return router
}

beforeEach(() => {
  localStorage.clear()
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'alice',
    role: ROLE.USER,
  })
  vi.spyOn(api, 'get').mockImplementation(async (url) => ({
    data: stubResponse(url),
  }))
})

afterEach(() => {
  vi.restoreAllMocks()
  useAuthStore.getState().auth.reset()
})

describe('model list page', () => {
  it('renders as a console section page instead of the public model square', async () => {
    await renderAt('/pricing', { catalog: true })

    expect(
      screen.getByRole('heading', { level: 2, name: 'Model List' })
    ).toBeVisible()
    expect(screen.getAllByRole('main')).toHaveLength(1)
    expect(
      screen.queryByRole('heading', { name: 'Model Square' })
    ).not.toBeInTheDocument()
    expect(
      screen.getByText('This site currently has 2 models enabled')
    ).toBeVisible()
    expect(screen.getByRole('heading', { name: ALPHA })).toBeVisible()
    expect(screen.getByRole('heading', { name: BETA })).toBeVisible()
  })

  it('combines vendor, group, model type and tag selections and resets them together', async () => {
    const user = userEvent.setup()
    await renderAt('/pricing?quotaType=request&endpointType=embeddings', {
      catalog: true,
    })

    const reset = screen.getByRole('button', { name: 'Reset' })
    expect(reset).toBeDisabled()
    expect(screen.getByRole('heading', { name: ALPHA })).toBeVisible()
    await user.click(screen.getByRole('button', { name: /^IMAGE\s*1$/ }))
    expect(screen.queryByRole('heading', { name: ALPHA })).toBeNull()
    expect(screen.getByRole('heading', { name: BETA })).toBeVisible()
    await user.click(screen.getByRole('button', { name: /^default/ }))
    const tag = screen.getByRole('button', { name: /^Vision\s*1$/ })
    await user.click(tag)
    expect(tag).toHaveAttribute('aria-pressed', 'true')
    await user.click(screen.getByRole('button', { name: 'Vendor A' }))
    expect(screen.queryByRole('heading', { name: BETA })).toBeNull()
    expect(screen.getByRole('button', { name: /^Filter\s*4$/ })).toBeVisible()
    await user.click(tag)
    expect(tag).toHaveAttribute('aria-pressed', 'false')
    await user.click(reset)
    expect(reset).toBeDisabled()
    expect(screen.getByRole('heading', { name: ALPHA })).toBeVisible()
    expect(screen.getByRole('heading', { name: BETA })).toBeVisible()
  })

  it('opens pricing and API details from the list without showing or fetching performance data', async () => {
    const user = userEvent.setup()
    await renderAt(`/pricing?search=${ALPHA}`, { catalog: true })

    await user.click(screen.getByRole('button', { name: 'Details' }))
    expect(
      await screen.findByRole('tab', { name: 'Overview' })
    ).toHaveAttribute('aria-selected', 'true')
    expect(screen.getByRole('tab', { name: 'API' })).toBeVisible()
    expect(
      screen.queryByRole('tab', { name: 'Performance' })
    ).not.toBeInTheDocument()
    expect(screen.queryByText('Average latency')).not.toBeInTheDocument()
    expect(
      vi.mocked(api.get).mock.calls.map(([url]) => url)
    ).not.toContainEqual(expect.stringMatching(/^\/api\/perf-metrics/))
  })

  it('narrows the list from the search field without taking ⌘K from the console search', async () => {
    const user = userEvent.setup()
    await renderAt('/pricing', { catalog: true })

    const search = screen.getByRole('textbox', { name: 'Search models' })
    await user.type(search, 'alpha')

    expect(screen.getByRole('heading', { name: ALPHA })).toBeVisible()
    await waitFor(() =>
      expect(
        screen.queryByRole('heading', { name: BETA })
      ).not.toBeInTheDocument()
    )

    search.blur()
    const shortcut = new KeyboardEvent('keydown', {
      key: 'k',
      metaKey: true,
      bubbles: true,
      cancelable: true,
    })
    document.body.dispatchEvent(shortcut)
    expect(shortcut.defaultPrevented).toBe(false)
    expect(search).not.toHaveFocus()
  })

  it('leaves the search field on Escape', async () => {
    const user = userEvent.setup()
    await renderAt('/pricing', { catalog: true })

    const search = screen.getByRole('textbox', { name: 'Search models' })
    await user.click(search)
    expect(search).toHaveFocus()
    await user.keyboard('{Escape}')
    expect(search).not.toHaveFocus()
  })

  it('fills the section with a loading skeleton and withholds the model count until loaded', async () => {
    await renderAt('/pricing', { catalog: false })

    expect(
      screen.getByRole('heading', { level: 2, name: 'Model List' })
    ).toBeVisible()
    expect(document.querySelector('[aria-busy="true"]')).not.toBeNull()
    expect(
      screen.queryByText('This site currently has 0 models enabled')
    ).not.toBeInTheDocument()
  })
})

describe('model details page', () => {
  it('keeps performance available on the standalone model page', async () => {
    await renderAt(`/pricing/${ALPHA}`, { catalog: true })
    expect(screen.getByRole('tab', { name: 'Performance' })).toBeVisible()
    expect(screen.getByText('Average latency')).toBeVisible()
  })

  it('returns to the list with the filters it was opened with', async () => {
    const user = userEvent.setup()
    const router = await renderAt(`/pricing/${ALPHA}?sort=name&view=table`, {
      catalog: true,
    })

    expect(
      screen.getByRole('heading', { level: 2, name: 'Model details' })
    ).toBeVisible()
    expect(screen.getByRole('heading', { name: ALPHA })).toBeVisible()

    await user.click(screen.getByRole('button', { name: 'Back' }))

    expect(router.state.location.pathname).toBe('/pricing')
    expect(router.state.location.search).toMatchObject({
      sort: 'name',
      view: 'table',
    })
    expect(
      await screen.findByRole('heading', { level: 2, name: 'Model List' })
    ).toBeVisible()
  })

  it('keeps the back action available while the catalog is loading', async () => {
    await renderAt(`/pricing/${ALPHA}`, { catalog: false })

    expect(screen.getByRole('button', { name: 'Back' })).toBeVisible()
    expect(
      screen.queryByRole('heading', { name: ALPHA })
    ).not.toBeInTheDocument()
  })

  it('offers the way back when the model does not exist', async () => {
    const user = userEvent.setup()
    const router = await renderAt('/pricing/missing-model', {
      catalog: true,
    })

    expect(screen.getByText('Model not found')).toBeVisible()

    await user.click(screen.getByRole('button', { name: 'Back to Models' }))

    expect(router.state.location.pathname).toBe('/pricing')
  })
})
