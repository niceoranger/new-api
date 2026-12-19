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
  type NotFoundRouteProps,
  RouterProvider,
} from '@tanstack/react-router'
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import {
  AuthenticatedLayout,
  MobileDrawer,
  SectionPageLayout,
} from '@/components/layout'
import { Button } from '@/components/ui/button'
import { DirectionProvider } from '@/context/direction-provider'
import { api } from '@/lib/api'
import { useAuthStore } from '@/stores/auth-store'

let client: QueryClient
let statusData: Record<string, unknown>

beforeEach(() => {
  statusData = {}
  window.localStorage.clear()
  for (const name of [
    'sidebar_state',
    'layout_collapsible',
    'layout_variant',
  ]) {
    document.cookie = `${name}=; max-age=0; path=/`
  }
  client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'console-user',
    role: 1,
    group: 'vip',
    quota: 250000,
  })
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/status') return { data: { data: statusData } }
    throw new Error(`Unexpected request: ${url}`)
  })
})

afterEach(() => {
  cleanup()
  client.clear()
  useAuthStore.setState(useAuthStore.getInitialState(), true)
})

/** A page of the console, rendered where the router finds no route. */
type NotFoundPage = (props: NotFoundRouteProps) => ReactNode

/** A console page with a title, a subtitle and a table; `withActions` adds a page-level button. */
function LogsPage(props: { withActions?: boolean }) {
  return (
    <SectionPageLayout>
      <SectionPageLayout.Title>Usage Logs</SectionPageLayout.Title>
      <SectionPageLayout.Description>
        Requests billed to your account.
      </SectionPageLayout.Description>
      {props.withActions && (
        <SectionPageLayout.Actions>
          <Button variant='outline'>Refresh</Button>
        </SectionPageLayout.Actions>
      )}
      <SectionPageLayout.Content>
        <p>Logs table</p>
      </SectionPageLayout.Content>
    </SectionPageLayout>
  )
}

async function renderConsole(page: NotFoundPage = () => null) {
  const router = createRouter({
    routeTree: createRootRoute({
      component: AuthenticatedLayout,
      notFoundComponent: page,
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

function consoleHeader() {
  return within(screen.getByRole('banner'))
}

describe('AuthenticatedLayout', () => {
  it('keeps the brand in the sidebar and the site tabs out of the header', async () => {
    await renderConsole()

    const brand = screen.getByRole('link', { name: 'Go to home' })
    expect(brand).toHaveAttribute('href', '/')
    expect(brand.closest('[data-slot="sidebar-header"]')).not.toBeNull()
    expect(screen.getByRole('banner')).not.toContainElement(brand)
    for (const title of ['Home', 'Console', 'About']) {
      expect(
        consoleHeader().queryByRole('link', { name: title })
      ).not.toBeInTheDocument()
    }
  })

  it.each([
    ['https://api.example.com/', 'api.example.com'],
    ['api.example.com', 'api.example.com'],
  ])(
    'shows the host of the server address %s under the site name instead of the version',
    async (serverAddress, host) => {
      statusData = { server_address: serverAddress, version: 'v1.0.0' }
      await renderConsole()

      const brand = screen.getByRole('link', { name: 'Go to home' })
      // The brand settles once the site status has arrived.
      await waitFor(() => expect(brand).toHaveTextContent(host))
      expect(brand).not.toHaveTextContent('v1.0.0')
    }
  )

  it.each([undefined, 'https://[not a host'])(
    'shows the host of the current page under the site name when the server address is %s',
    async (serverAddress) => {
      statusData = { server_address: serverAddress }
      await renderConsole()

      expect(
        screen.getByRole('link', { name: 'Go to home' })
      ).toHaveTextContent(window.location.host)
    }
  )

  it('hides the sidebar toggle while the sidebar is expanded', async () => {
    await renderConsole()

    // The sidebar still collapses from its own rail, which stays available.
    expect(
      consoleHeader().queryByRole('button', { name: 'Toggle Sidebar' })
    ).toBeNull()
  })

  it('offers the sidebar toggle in the header once the sidebar is collapsed', async () => {
    document.cookie = 'sidebar_state=false; path=/'
    await renderConsole()

    expect(
      consoleHeader().getByRole('button', { name: 'Toggle Sidebar' })
    ).toBeVisible()
  })

  it('shows the page title and description in the header only', async () => {
    await renderConsole(() => <LogsPage />)

    const header = consoleHeader()
    expect(
      header.getByRole('heading', { level: 2, name: 'Usage Logs' })
    ).toBeVisible()
    expect(header.getByText('Requests billed to your account.')).toBeVisible()
    expect(
      screen.getAllByRole('heading', { level: 2, name: 'Usage Logs' })
    ).toHaveLength(1)
  })

  it('leaves the page actions in the page', async () => {
    await renderConsole(() => <LogsPage withActions />)

    expect(
      consoleHeader().queryByRole('button', { name: 'Refresh' })
    ).toBeNull()
    expect(screen.getByRole('button', { name: 'Refresh' })).toBeVisible()
    expect(screen.getByText('Logs table')).toBeVisible()
  })

  it('starts the page content right below the header when a page has no actions', async () => {
    await renderConsole(() => <LogsPage />)

    // No bar is left between the header and the content: the content is the
    // first block of the page. The page panel and the page are both `<main>`.
    const page = screen.getAllByRole('main').at(-1) as HTMLElement
    expect(page.firstElementChild).toBe(
      screen.getByText('Logs table').parentElement
    )
  })

  it('lists the account controls as theme, notifications, docs, language, balance and profile', async () => {
    await renderConsole()

    const header = consoleHeader()
    const controls = [
      header.getByRole('button', { name: 'Toggle theme' }),
      header.getByRole('button', { name: 'Notifications' }),
      header.getByRole('button', { name: 'Tutorials' }),
      header.getByRole('button', { name: /Change language/ }),
      header.getByRole('link', { name: 'Balance' }),
      header.getByRole('button', { name: /console-user/ }),
    ]
    for (const [index, control] of controls.slice(1).entries()) {
      expect(
        controls[index].compareDocumentPosition(control) &
          Node.DOCUMENT_POSITION_FOLLOWING,
        `control ${index + 2} follows control ${index + 1}`
      ).toBeTruthy()
    }
  })

  it('keeps the search box and the palette button out of the header', async () => {
    await renderConsole()

    const header = consoleHeader()
    expect(header.queryByRole('button', { name: 'Search' })).toBeNull()
    expect(
      header.queryByRole('button', { name: 'Open theme settings' })
    ).toBeNull()
  })

  it('links the docs entry to the docs page of the site', async () => {
    await renderConsole()

    expect(
      consoleHeader().getByRole('button', { name: 'Tutorials' })
    ).toHaveAttribute('href', '/docs')
  })

  it('opens the docs site configured for the site in a new tab', async () => {
    statusData = { docs_link: 'https://docs.example.com/guide' }
    await renderConsole()

    // The site status, and with it the docs link, arrives after the first
    // render and turns the entry into an external link.
    await waitFor(() => {
      const docs = consoleHeader().getByRole('button', { name: 'Tutorials' })
      expect(docs).toHaveAttribute('href', 'https://docs.example.com/guide')
      expect(docs).toHaveAttribute('target', '_blank')
      expect(docs).toHaveAttribute('rel', 'noopener noreferrer')
    })
  })

  it('drops the docs entry when the docs module is turned off', async () => {
    statusData = { HeaderNavModules: JSON.stringify({ docs: false }) }
    await renderConsole()

    await waitFor(() =>
      expect(
        consoleHeader().queryByRole('button', { name: 'Tutorials' })
      ).toBeNull()
    )
  })

  it('shows the code of the current language on the language trigger', async () => {
    await renderConsole()

    expect(
      consoleHeader().getByRole('button', { name: /Change language/ })
    ).toHaveTextContent('EN')
  })

  it('shows the name and role of the signed-in user on the profile trigger', async () => {
    await renderConsole()

    const profile = consoleHeader().getByRole('button', {
      name: /console-user/,
    })
    expect(profile).toHaveTextContent('console-user')
    expect(profile).toHaveTextContent('User')
  })

  it('shows the account role without the assigned group in the open profile menu', async () => {
    const user = userEvent.setup()
    await renderConsole()

    await user.click(
      consoleHeader().getByRole('button', { name: /console-user/ })
    )

    const menu = await screen.findByRole('menu')
    expect(within(menu).getByText('console-user')).toBeVisible()
    expect(within(menu).getByText('User')).toBeVisible()
    expect(menu).not.toHaveTextContent(/vip|·/i)
  })

  it('shows the role without the group or separator in the mobile drawer', async () => {
    await renderConsole(() => (
      <nav aria-label='Mobile'>
        <MobileDrawer
          isOpen
          onClose={vi.fn()}
          homeUrl='/'
          displayLogo={null}
          displaySiteName='Console'
          loading={false}
          logoLoaded
          mobileLinksList={[]}
          showAuthButtons
          user={useAuthStore.getState().auth.user}
        />
      </nav>
    ))

    const drawer = screen.getByRole('navigation', { name: 'Mobile' })
    expect(within(drawer).getByText('console-user')).toBeInTheDocument()
    expect(within(drawer).getByText('User')).toBeInTheDocument()
    expect(drawer).not.toHaveTextContent(/vip|·/i)
  })

  it('opens the theme settings from the theme menu', async () => {
    const user = userEvent.setup()
    await renderConsole()

    await user.click(
      consoleHeader().getByRole('button', { name: 'Toggle theme' })
    )
    await user.click(
      await screen.findByRole('menuitem', { name: 'Theme Settings' })
    )

    const dialog = await screen.findByRole('dialog')
    expect(dialog).toHaveTextContent(
      'Adjust the appearance and layout to suit your preferences.'
    )
  })
})
