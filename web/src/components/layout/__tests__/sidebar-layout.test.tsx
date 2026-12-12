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
import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'

import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { renderHook } from '@testing-library/react'
import type { ReactNode } from 'react'
import { afterEach, beforeEach, expect, test, vi } from 'vitest'

import type { NavGroup } from '@/components/layout/types'
import { useSidebarConfig } from '@/hooks/use-sidebar-config'
import { useSidebarData } from '@/hooks/use-sidebar-data'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

/*
 * Layout contract of the root sidebar: the fullest navigation stays visible
 * without scrolling. jsdom does not lay out pages, so the height is
 * calculated from the sizes the console shell styles define.
 */

const consoleStyles = readFileSync(
  resolve(import.meta.dirname, '../../../styles/index.css'),
  'utf8'
)

/** Height of the viewport the sidebar is tuned for: a 1440p-class display. */
const REFERENCE_VIEWPORT_HEIGHT = 1393
/** Space the inset variant leaves above and below the sidebar (`p-2`). */
const INSET_PADDING = 8
/** Space around the brand in the sidebar header (`p-2`). */
const BRAND_PADDING = 16
/** Spacing that comes from the sidebar primitives instead of the stylesheet. */
const CONTENT_PADDING = 16 // `py-2`
const SECTION_PADDING = 8 // `py-1`
const ENTRY_GAP = 4 // `gap-1`
const NESTED_ENTRY_HEIGHT = 28 // `h-7`
const NESTED_LIST_PADDING = 4 // `py-0.5`

/** Declarations of the stylesheet rule that lists `selector`. */
function ruleFor(
  selector: string,
  css = consoleStyles
): Record<string, string> {
  const rules = css.replaceAll(/\/\*[\s\S]*?\*\//g, '').replaceAll(/\s+/g, ' ')
  for (const [, selectors, body] of rules.matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
    if (!selectors.split(',').some((item) => item.trim() === selector)) continue
    return Object.fromEntries(
      body
        .split(';')
        .map((declaration) => declaration.trim().split(':'))
        .filter(([property]) => property)
        .map(([property, ...value]) => [
          property.trim(),
          value.join(':').trim(),
        ])
    )
  }
  throw new Error(`No stylesheet rule for ${selector}`)
}

function toPx(value: string): number {
  const amount = Number.parseFloat(value)
  return value.endsWith('rem') ? amount * 16 : amount
}

function labelHeight(): number {
  return toPx(
    ruleFor(".console-shell [data-slot='sidebar-group-label']")[
      '--sidebar-group-label-height'
    ]
  )
}

function entryHeight(): number {
  return toPx(
    ruleFor(".console-shell [data-slot='sidebar-menu-button']").height
  )
}

/** Height of the sidebar content; `nestedEntries` are listed under an expanded entry. */
function navigationHeight(groups: NavGroup[], nestedEntries = 0): number {
  const entries = groups.reduce((sum, group) => sum + group.items.length, 0)
  const gaps = groups.reduce((sum, group) => sum + group.items.length - 1, 0)
  const nestedList =
    nestedEntries > 0
      ? nestedEntries * NESTED_ENTRY_HEIGHT +
        (nestedEntries - 1) * ENTRY_GAP +
        NESTED_LIST_PADDING
      : 0
  return (
    CONTENT_PADDING +
    groups.length * (SECTION_PADDING + labelHeight()) +
    entries * entryHeight() +
    gaps * ENTRY_GAP +
    nestedList
  )
}

/** Height the sidebar content may take on the reference viewport. */
function availableHeight(): number {
  // The sidebar runs the full height of the console, under the brand row;
  // the page header tops the page panel next to it.
  const brandHeight = toPx(
    ruleFor(
      ".console-shell [data-slot='sidebar-header'] [data-slot='sidebar-menu-button']"
    ).height
  )
  return (
    REFERENCE_VIEWPORT_HEIGHT - INSET_PADDING * 2 - BRAND_PADDING - brandHeight
  )
}

/** The navigation of a super administrator with every module enabled. */
function renderRootNavigation(): NavGroup[] {
  const client = new QueryClient()
  client.setQueryData(['status'], { SidebarModulesAdmin: '' })
  useAuthStore.getState().auth.setUser({
    id: 1,
    username: 'root',
    role: ROLE.SUPER_ADMIN,
  })
  function Wrapper(props: { children: ReactNode }) {
    return (
      <QueryClientProvider client={client}>
        {props.children}
      </QueryClientProvider>
    )
  }
  const { result } = renderHook(
    () => useSidebarConfig(useSidebarData().navGroups),
    { wrapper: Wrapper }
  )
  return result.current
}

beforeEach(() => {
  vi.stubGlobal('localStorage', {
    getItem: () => null,
    setItem: () => undefined,
    removeItem: () => undefined,
  })
})

afterEach(() => {
  vi.unstubAllGlobals()
  useAuthStore.getState().auth.reset()
})

test('lists every entry without scrolling on the reference viewport', () => {
  const height = navigationHeight(renderRootNavigation())

  expect(height, `The navigation is ${height}px tall`).toBeLessThanOrEqual(
    availableHeight()
  )
})

test('keeps fitting once the Logs entry is expanded', () => {
  const groups = renderRootNavigation()
  const nestedEntries =
    groups
      .find((group) => group.id === 'general')
      ?.items.find((item) => item.title === 'Logs')?.items?.length ?? 0

  expect(nestedEntries, 'The Logs entry holds the log pages').toBeGreaterThan(0)
  const height = navigationHeight(groups, nestedEntries)

  expect(height, `The navigation is ${height}px tall`).toBeLessThanOrEqual(
    availableHeight()
  )
})

test('gives rows with nested entries the height of every other row', () => {
  const trigger = ruleFor(".console-shell [data-slot='collapsible-trigger']")

  expect(toPx(trigger.height)).toBe(entryHeight())
})

test('keeps section titles more compact than entries and nested entries smaller', () => {
  const label = ruleFor(".console-shell [data-slot='sidebar-group-label']")
  const entry = ruleFor(".console-shell [data-slot='sidebar-menu-button']")
  const nested = ruleFor(".console-shell [data-slot='sidebar-menu-sub-button']")

  expect(labelHeight()).toBeLessThan(entryHeight())
  expect(toPx(label['font-size'])).toBeLessThan(toPx(entry['font-size']))
  expect(toPx(nested['font-size'])).toBeLessThan(toPx(entry['font-size']))
})

test('collapses each section title exactly in icon-collapsed mode', () => {
  const collapsedLabel = ruleFor(
    ".console-shell [data-collapsible='icon'] [data-slot='sidebar-group-label']"
  )

  expect(collapsedLabel['margin-top']).toBe(
    'calc(-1 * var(--sidebar-group-label-height))'
  )
})
