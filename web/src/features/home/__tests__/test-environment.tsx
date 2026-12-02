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
import { render } from '@testing-library/react'
import i18next from 'i18next'
import type { ReactNode } from 'react'
import { afterEach, beforeAll, beforeEach, vi } from 'vitest'

import enTranslations from '@/i18n/locales/en.json'
import { createAppQueryClient } from '@/lib/query-client'
import { STATUS_QUERY_KEY } from '@/lib/status-query'
import { useSystemConfigStore } from '@/stores/system-config-store'

export const SYSTEM_NAME = 'Acme Gateway'
export const LOGO = '/acme-logo.png'

// Every path the landing page links to, so <Link> targets resolve
const ROUTE_PATHS = [
  '/',
  '/sign-up',
  '/dashboard',
  '/pricing',
  '/wallet',
  '/about',
  '/user-agreement',
  '/privacy-policy',
]

/** jsdom has no IntersectionObserver; report every observed element as in view */
class IntersectionObserverStub implements IntersectionObserver {
  readonly root = null
  readonly rootMargin = ''
  readonly scrollMargin = ''
  readonly thresholds: readonly number[] = []

  constructor(private callback: IntersectionObserverCallback) {}
  observe(target: Element) {
    this.callback(
      [{ isIntersecting: true, target } as IntersectionObserverEntry],
      this as unknown as IntersectionObserver
    )
  }
  unobserve() {}
  disconnect() {}
  takeRecords() {
    return []
  }
}

export function setupHomeTestEnvironment() {
  beforeAll(async () => {
    // Initialise i18next the way src/i18n/config.ts does. The shared test setup
    // creates a bare instance, which would otherwise escape "/" inside
    // interpolated URLs and treat ":" in keys as a namespace separator.
    await i18next.init({
      lng: 'en',
      fallbackLng: 'en',
      nsSeparator: false,
      interpolation: { escapeValue: false },
      resources: { en: { translation: enTranslations.translation } },
    })
  })

  beforeEach(() => {
    vi.stubGlobal('IntersectionObserver', IntersectionObserverStub)
    useSystemConfigStore.setState({
      config: {
        systemName: SYSTEM_NAME,
        logo: LOGO,
        currency: useSystemConfigStore.getState().config.currency,
      },
      loading: false,
      loadedLogoUrl: LOGO,
    })
  })

  afterEach(() => {
    vi.unstubAllGlobals()
  })
}

export function createHomeTestClient(): QueryClient {
  const client = createAppQueryClient()
  // Both queries are pre-seeded so no test reaches the network
  client.setQueryData(STATUS_QUERY_KEY, {
    version: 'v1.0.0',
    system_name: SYSTEM_NAME,
  })
  client.setQueryData(['pricing'], pricingData(PUBLISHED_GROUPS))
  return client
}

/** Groups as the running backend publishes them: descriptions plus a separate ratio map */
export const PUBLISHED_GROUPS = {
  default: { description: 'Pay as you go', ratio: 1 },
  vip: { description: 'For teams', ratio: 0.3 },
  svip: { description: 'For heavy users', ratio: 0.6 },
}

/** Minimal `/api/pricing` payload: the home page only reads the group maps */
export function pricingData(
  groups: Record<string, { description: string; ratio: number }>
) {
  return {
    success: true,
    data: [],
    vendors: [],
    group_ratio: Object.fromEntries(
      Object.entries(groups).map(([name, group]) => [name, group.ratio])
    ),
    usable_group: Object.fromEntries(
      Object.entries(groups).map(([name, group]) => [name, group.description])
    ),
    supported_endpoint: {},
    auto_groups: [],
  }
}

/** Loads the route tree first so the first render already contains `ui` */
export async function renderWithRouter(
  ui: ReactNode,
  options: { client: QueryClient; path?: string }
) {
  const root = createRootRoute({
    component: () => (
      <QueryClientProvider client={options.client}>{ui}</QueryClientProvider>
    ),
  })
  const children = ROUTE_PATHS.map((path) =>
    createRoute({
      getParentRoute: () => root,
      path,
      component: () => null,
    })
  )
  const router = createRouter({
    routeTree: root.addChildren(children),
    history: createMemoryHistory({ initialEntries: [options.path ?? '/'] }),
  })
  await router.load()
  return render(<RouterProvider router={router} />)
}
