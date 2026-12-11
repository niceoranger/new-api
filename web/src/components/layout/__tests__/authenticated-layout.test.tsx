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
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { cleanup, render, screen, within } from '@testing-library/react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { DirectionProvider } from '@/context/direction-provider'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

import { AuthenticatedLayout } from '../components/authenticated-layout'

let client: QueryClient

beforeEach(() => {
  window.localStorage.clear()
  client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'console-user',
    role: 1,
    quota: 0,
  })
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/status') return { data: { data: {} } }
    throw new Error(`Unexpected request: ${url}`)
  })
})

afterEach(() => {
  cleanup()
  client.clear()
  useAuthStore.setState(useAuthStore.getInitialState(), true)
})

async function renderConsole() {
  const router = createRouter({
    routeTree: createRootRoute({
      component: AuthenticatedLayout,
      notFoundComponent: () => null,
    }),
    history: createMemoryHistory({ initialEntries: ['/dashboard/overview'] }),
  })
  await router.load()
  return render(
    <QueryClientProvider client={client}>
      {/* The app mounts the direction context above the router; the header's
          config drawer reads it. */}
      <DirectionProvider>
        <RouterProvider router={router} />
      </DirectionProvider>
    </QueryClientProvider>
  )
}

describe('AuthenticatedLayout', () => {
  it('leaves the site tabs out of the console header', async () => {
    await renderConsole()

    const header = within(screen.getByRole('banner'))
    expect(header.getByRole('link', { name: 'Go to home' })).toBeVisible()
    for (const title of ['Home', 'Console', 'Docs', 'About']) {
      expect(
        header.queryByRole('link', { name: title })
      ).not.toBeInTheDocument()
    }
  })
})
