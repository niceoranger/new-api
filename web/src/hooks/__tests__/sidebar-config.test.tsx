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
import {
  act,
  cleanup,
  render,
  renderHook,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { checkIsActive } from '@/components/layout/lib/url-utils'
import type { NavCollapsible, NavGroup } from '@/components/layout/types'
import { invalidateModelPricing } from '@/features/model-pricing/api'
import {
  parseSidebarModulesAdmin,
  serializeSidebarModulesAdmin,
} from '@/features/system-settings/maintenance/config'
import {
  MODEL_PRICING_ISSUES_QUERY_KEY,
  type ModelPricingIssue,
} from '@/features/system-settings/models/pricing-issues'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { useSidebarConfig } from '../use-sidebar-config'
import { useSidebarData } from '../use-sidebar-data'
import { useSidebarView } from '../use-sidebar-view'
import { useTopNavLinks } from '../use-top-nav-links'

beforeEach(() => {
  vi.stubGlobal('localStorage', {
    getItem: () => null,
    setItem: () => undefined,
    removeItem: () => undefined,
  })
})

afterEach(() => {
  cleanup()
  vi.unstubAllGlobals()
  useAuthStore.getState().auth.reset()
})

function sidebarFor(
  admin?: object,
  user?: object,
  canConfigure = true,
  status: Record<string, unknown> = {}
) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  client.setQueryData(['status'], {
    ...status,
    SidebarModulesAdmin: admin ? JSON.stringify(admin) : '',
  })
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'alice',
    role: 1,
    permissions: { sidebar_settings: canConfigure },
    sidebar_modules: user ? JSON.stringify(user) : '',
  })
  function Wrapper(props: { children: ReactNode }) {
    return (
      <QueryClientProvider client={client}>
        {props.children}
      </QueryClientProvider>
    )
  }
  const rendered = renderHook(
    () => useSidebarConfig(useSidebarData().navGroups),
    { wrapper: Wrapper }
  )
  return { ...rendered, Wrapper }
}

/** Titles of every entry a user can reach, entries nested under a parent included. */
function allEntryTitles(groups: NavGroup[]): string[] {
  return groups
    .flatMap((group) => group.items)
    .flatMap((item) => [
      item.title,
      ...(item.items ?? []).map((sub) => sub.title),
    ])
}

/** The collapsible Logs entry of the General section. */
function logsEntry(groups: NavGroup[]) {
  const logs = groups
    .find((group) => group.id === 'general')
    ?.items.find((item) => item.title === 'Logs')
  expect(logs).toBeDefined()
  return logs as NavCollapsible
}

describe('security sidebar visibility', () => {
  it('old configurations show Security & Access immediately after Profile and keep API Keys', () => {
    const { result } = sidebarFor(
      { personal: { enabled: true, personal: true, topup: true } },
      { personal: { enabled: true, personal: true } }
    )
    const titles =
      result.current
        .find((group) => group.id === 'personal')
        ?.items.map((item) => item.title) ?? []
    expect(titles).toEqual([
      'Wallet',
      'My Orders',
      'Affiliate',
      'Support Tickets',
      'Daily Lottery',
      'Invoice Requests',
      'Profile',
      'Security & Access',
    ])
    expect(
      result.current
        .flatMap((group) => group.items)
        .some((item) => item.title === 'API Keys')
    ).toBe(true)
  })
  it('admin and user settings can hide the newly mapped console and personal modules', () => {
    const { result } = sidebarFor(
      {
        console: { enabled: true, channel_status: false, model_monitor: false },
        personal: { enabled: true, lottery: false, invoices: false },
      },
      {
        personal: {
          enabled: true,
          orders: false,
          affiliate: false,
          tickets: false,
        },
      }
    )
    const titles = result.current
      .flatMap((group) => group.items)
      .map((item) => item.title)
    for (const hidden of [
      'Channel Status',
      'Model Monitor',
      'My Orders',
      'Affiliate',
      'Support Tickets',
      'Daily Lottery',
      'Invoice Requests',
    ]) {
      expect(titles).not.toContain(hidden)
    }
    expect(titles).toContain('Wallet')
    expect(titles).toContain('Profile')
  })
  it.each([
    [{ personal: { enabled: true, security: false } }, undefined],
    [{ personal: { enabled: false } }, { personal: { security: true } }],
    [undefined, { personal: { enabled: true, security: false } }],
    [undefined, { personal: { enabled: false } }],
  ])(
    'admin or user disablement hides Security & Access (%j, %j)',
    (admin, user) => {
      const { result } = sidebarFor(admin, user)
      expect(
        result.current
          .flatMap((group) => group.items)
          .some((item) => item.title === 'Security & Access')
      ).toBe(false)
    }
  )
  it('users without sidebar configuration permission retain the admin view', () => {
    const { result } = sidebarFor(
      undefined,
      { personal: { security: false } },
      false
    )
    expect(
      result.current
        .flatMap((group) => group.items)
        .some((item) => item.title === 'Security & Access')
    ).toBe(true)
  })
})

describe('audit log sidebar entry', () => {
  it('admin settings default Audit Logs to visible and preserve its independent toggle when saved', () => {
    const config = parseSidebarModulesAdmin(
      '{"console":{"enabled":true,"log":true}}'
    )
    expect(config.console.audit).toBe(true)
    config.console.audit = false
    const saved = parseSidebarModulesAdmin(serializeSidebarModulesAdmin(config))
    const { result } = sidebarFor(saved)
    const titles = allEntryTitles(result.current)
    expect(titles).not.toContain('Audit Logs')
    expect(titles).toContain('Usage Logs')
  })

  it('legacy configurations nest Usage Logs, Audit Logs and Task Logs under one Logs entry', () => {
    const { result } = sidebarFor(
      { console: { enabled: true, log: true } },
      { console: { enabled: true, log: true } }
    )
    const logs = logsEntry(result.current)
    expect(logs.items.map((subItem) => subItem.title)).toEqual([
      'Usage Logs',
      'Audit Logs',
      'Task Logs',
    ])
    const selected = logs.items.filter((subItem) =>
      checkIsActive('/usage-logs/audit', subItem)
    )
    expect(selected.map((subItem) => subItem.title)).toEqual(['Audit Logs'])
  })

  it.each([
    [{ console: { enabled: true, audit: false } }, undefined],
    [{ console: { enabled: false } }, { console: { audit: true } }],
    [undefined, { console: { enabled: true, audit: false } }],
    [undefined, { console: { enabled: false } }],
  ])(
    'admin and personal visibility rules can hide Audit Logs (%j, %j)',
    (admin, user) => {
      const { result } = sidebarFor(admin, user)
      expect(allEntryTitles(result.current)).not.toContain('Audit Logs')
    }
  )

  it('hiding Usage Logs does not hide the independently configured Audit Logs entry', () => {
    const { result } = sidebarFor({ console: { enabled: true, log: false } })
    expect(allEntryTitles(result.current)).not.toContain('Usage Logs')
    expect(
      logsEntry(result.current).items.map((subItem) => subItem.title)
    ).toEqual(['Audit Logs', 'Task Logs'])
  })

  it('the Logs entry is hidden when every log module is disabled', () => {
    const { result } = sidebarFor({
      console: {
        enabled: true,
        log: false,
        audit: false,
        midjourney: false,
        task: false,
      },
    })
    expect(allEntryTitles(result.current)).not.toContain('Logs')
  })

  it('Task Logs stays reachable under Logs when only the drawing module is enabled', () => {
    const { result } = sidebarFor({
      console: {
        enabled: true,
        log: false,
        audit: false,
        midjourney: true,
        task: false,
      },
    })
    expect(
      logsEntry(result.current).items.map((subItem) => subItem.title)
    ).toEqual(['Task Logs'])
  })

  it('the Logs entry opens on the drawing section owned by Task Logs', () => {
    const { result } = sidebarFor()
    const logs = logsEntry(result.current)
    expect(checkIsActive('/usage-logs/drawing', logs)).toBe(true)
    expect(checkIsActive('/usage-logs/audit', logs)).toBe(true)
    expect(checkIsActive('/dashboard/overview', logs)).toBe(false)
  })
})

describe('model list entry', () => {
  const PRICING_MODULE = {
    pricing: { enabled: true, requireAuth: false },
  }

  it('lists Model List directly above Channel Status in the General section', () => {
    const { result } = sidebarFor(undefined, undefined, true, {
      HeaderNavModules: PRICING_MODULE,
    })
    const general = result.current.find((group) => group.id === 'general')
    const titles = general?.items.map((item) => item.title) ?? []
    expect(titles).toEqual([
      'Dashboard',
      'API Keys',
      'Logs',
      'Model List',
      'Channel Status',
      'Model Monitor',
      'Playground',
    ])
    expect(
      general?.items.find((item) => item.title === 'Model List')?.url
    ).toBe('/pricing')
  })

  it('hides Model List together with the page when the pricing module is off', () => {
    const { result } = sidebarFor(undefined, undefined, true, {
      HeaderNavModules: { ...PRICING_MODULE, pricing: { enabled: false } },
    })

    expect(allEntryTitles(result.current)).not.toContain('Model List')
    expect(allEntryTitles(result.current)).toContain('Channel Status')
  })

  it('keeps the model catalog out of the header links, where it used to sit', () => {
    const { Wrapper } = sidebarFor(undefined, undefined, true, {
      HeaderNavModules: PRICING_MODULE,
    })
    const { result } = renderHook(() => useTopNavLinks(), { wrapper: Wrapper })

    expect(result.current.map((link) => link.href)).toEqual([
      '/',
      '/dashboard',
      '/docs',
      '/about',
    ])
  })
})

describe('account information group', () => {
  it('holds only the dashboard overview entry', () => {
    const { result } = sidebarFor()
    const group = result.current.find((item) => item.id === 'chat')

    expect(group?.title).toBe('Account information')
    expect(group?.items.map((item) => item.title)).toEqual([
      'Dashboard Overview',
    ])
    expect(group?.items[0]?.url).toBe('/dashboard/overview')
  })

  it('no longer offers the removed chat entry', () => {
    const { result } = sidebarFor()

    expect(allEntryTitles(result.current)).not.toContain('Chat')
  })

  it('takes the overview entry out of the General section', () => {
    const { result } = sidebarFor()
    const general = result.current.find((group) => group.id === 'general')
    const titles = general?.items.map((item) => item.title) ?? []

    expect(titles).not.toContain('Dashboard Overview')
    expect(titles[0]).toBe('Dashboard')
  })

  it('still hides the overview entry with the console dashboard switch', () => {
    const { result } = sidebarFor({
      console: { enabled: true, detail: false },
    })

    expect(allEntryTitles(result.current)).not.toContain('Dashboard Overview')
    expect(allEntryTitles(result.current)).toContain('API Keys')
  })
})

describe('admin group placement', () => {
  /** Lists the sections of the main navigation from top to bottom. */
  function SidebarSections() {
    const { navGroups } = useSidebarView()
    return (
      <ul aria-label='Sidebar sections'>
        {navGroups.map((group) => (
          <li key={group.id}>{group.title}</li>
        ))}
      </ul>
    )
  }

  async function renderSidebarSections(
    role: number
  ): Promise<(string | null)[]> {
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    client.setQueryData(['status'], { SidebarModulesAdmin: '' })
    useAuthStore.getState().auth.setUser({ id: 1, username: 'alice', role })
    const router = createRouter({
      routeTree: createRootRoute({ component: SidebarSections }),
      history: createMemoryHistory({ initialEntries: ['/dashboard/overview'] }),
    })
    await router.load()
    render(
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    )
    return within(screen.getByRole('list', { name: 'Sidebar sections' }))
      .getAllByRole('listitem')
      .map((item) => item.textContent)
  }

  it('administrators find the admin section at the top of the main navigation', async () => {
    expect(await renderSidebarSections(ROLE.ADMIN)).toEqual([
      'Admin',
      'Account information',
      'General',
      'Personal',
    ])
  })

  it('regular users, who have no admin section, still start with the account information', async () => {
    expect(await renderSidebarSections(ROLE.USER)).toEqual([
      'Account information',
      'General',
      'Personal',
    ])
  })
})

describe('playground entry', () => {
  it('by default closes the General section directly below Model Monitor and leaves the account information section', () => {
    const { result } = sidebarFor()
    const general = result.current.find((group) => group.id === 'general')
    const generalTail = general?.items.slice(-2) ?? []

    expect(generalTail.map((item) => item.title)).toEqual([
      'Model Monitor',
      'Playground',
    ])
    expect(generalTail.at(-1)?.url).toBe('/playground')
    expect(
      result.current
        .find((group) => group.id === 'chat')
        ?.items.map((item) => item.title)
    ).toEqual(['Dashboard Overview'])
  })

  it.each([
    [{ chat: { enabled: true, playground: false } }, undefined],
    [undefined, { chat: { enabled: true, playground: false } }],
    [{ chat: { enabled: false } }, undefined],
  ])(
    'disabling the playground switch or the whole chat area hides the Playground entry listed under General (%j, %j)',
    (admin, user) => {
      const { result } = sidebarFor(admin, user)
      const titles = allEntryTitles(result.current)

      expect(titles).not.toContain('Playground')
      expect(titles).toContain('Model Monitor')
    }
  )

  it('turning off Model Monitor keeps the Playground entry listed below it', () => {
    const { result } = sidebarFor({
      console: { enabled: true, model_monitor: false },
    })
    const titles = allEntryTitles(result.current)

    expect(titles).not.toContain('Model Monitor')
    expect(titles).toContain('Playground')
  })

  it('hides Playground by default in dual-domain split mode unless explicitly enabled', () => {
    const splitStatus = {
      server_address: 'https://console.example.com',
      public_api_base_url: 'https://api.example.com',
    }
    const defaultSplit = sidebarFor(undefined, undefined, true, splitStatus)
    expect(allEntryTitles(defaultSplit.result.current)).not.toContain(
      'Playground'
    )

    const explicitSplit = sidebarFor(
      { chat: { enabled: true, playground: true } },
      undefined,
      true,
      splitStatus
    )
    expect(allEntryTitles(explicitSplit.result.current)).toContain('Playground')
  })
})

describe('removed rankings page', () => {
  it('stays out of the header links even when an older configuration still enables it', () => {
    const { Wrapper } = sidebarFor(undefined, undefined, true, {
      // HeaderNavModules saved before the page was removed still carries the
      // rankings entry.
      HeaderNavModules: {
        pricing: { enabled: true, requireAuth: false },
        rankings: { enabled: true, requireAuth: false },
      },
    })
    const { result } = renderHook(() => useTopNavLinks(), { wrapper: Wrapper })

    expect(result.current.map((link) => link.href)).toEqual([
      '/',
      '/dashboard',
      '/docs',
      '/about',
    ])
    expect(result.current.map((link) => link.title)).not.toContain('Rankings')
  })
})

describe('model pricing badge', () => {
  function issue(modelName: string, pluginKey: string): ModelPricingIssue {
    return {
      model_name: modelName,
      plugin_key: pluginKey,
      plugin_name: pluginKey,
      reason: 'unconfigured',
    }
  }

  /** Lists the sidebar entries of the current view that carry a badge. */
  function BadgedEntries() {
    const { navGroups } = useSidebarView()
    const entries = navGroups
      .flatMap((group) => group.items)
      .flatMap((item) => [item, ...(item.items ?? [])])
      .filter((item) => item.badge)
    return (
      <ul aria-label='Badged entries'>
        {entries.map((item) => (
          <li key={item.title}>{`${item.title}: ${item.badge}`}</li>
        ))}
      </ul>
    )
  }

  async function renderSidebar(
    path: string,
    role: number,
    issues: () => ModelPricingIssue[]
  ) {
    const get = vi.spyOn(api, 'get').mockImplementation(async (url) => ({
      data: {
        success: true,
        data: url === '/api/option/model_pricing/issues' ? issues() : {},
      },
    }))
    const client = new QueryClient({
      defaultOptions: { queries: { retry: false } },
    })
    client.setQueryData(['status'], { SidebarModulesAdmin: '' })
    useAuthStore.getState().auth.setUser({ id: 1, username: 'root', role })
    const router = createRouter({
      routeTree: createRootRoute({ component: BadgedEntries }),
      history: createMemoryHistory({ initialEntries: [path] }),
    })
    await router.load()
    render(
      <QueryClientProvider client={client}>
        <RouterProvider router={router} />
      </QueryClientProvider>
    )
    return { client, get }
  }

  function badgedEntries() {
    return screen
      .getByRole('list', { name: 'Badged entries' })
      .querySelectorAll('li')
  }

  it('counts each task model once on the System Settings entry of the main sidebar', async () => {
    await renderSidebar('/dashboard/overview', ROLE.SUPER_ADMIN, () => [
      issue('kling-v3', 'kling'),
      issue('shared-video', 'alpha'),
      issue('shared-video', 'beta'),
    ])

    expect(await screen.findByText('System Settings: 2')).toBeInTheDocument()
    expect(badgedEntries()).toHaveLength(1)
  })

  it('inside System Settings shows the count on Billing & Payment and Model Pricing', async () => {
    await renderSidebar('/system-settings/site', ROLE.SUPER_ADMIN, () => [
      issue('kling-v3', 'kling'),
    ])

    expect(await screen.findByText('Model Pricing: 1')).toBeInTheDocument()
    expect(screen.getByText('Billing & Payment: 1')).toBeInTheDocument()
    expect(badgedEntries()).toHaveLength(2)
  })

  it('follows plugin changes and saved prices without a page reload', async () => {
    let issues = [issue('kling-v3', 'kling')]
    const { client } = await renderSidebar(
      '/dashboard/overview',
      ROLE.SUPER_ADMIN,
      () => issues
    )
    await screen.findByText('System Settings: 1')

    // A plugin action refreshes the count it may have changed.
    issues = [issue('kling-v3', 'kling'), issue('vidu-q3', 'vidu')]
    await act(() =>
      client.invalidateQueries({ queryKey: MODEL_PRICING_ISSUES_QUERY_KEY })
    )
    expect(await screen.findByText('System Settings: 2')).toBeInTheDocument()

    // Every pricing save runs this invalidation.
    issues = []
    await act(() => invalidateModelPricing(client))
    await waitFor(() => expect(badgedEntries()).toHaveLength(0))
  })

  it('never asks for the count below the super administrator role', async () => {
    const { get } = await renderSidebar(
      '/dashboard/overview',
      ROLE.ADMIN,
      () => [issue('kling-v3', 'kling')]
    )

    expect(
      await screen.findByRole('list', { name: 'Badged entries' })
    ).toBeInTheDocument()
    expect(get).not.toHaveBeenCalledWith('/api/option/model_pricing/issues')
    expect(badgedEntries()).toHaveLength(0)
  })
})
