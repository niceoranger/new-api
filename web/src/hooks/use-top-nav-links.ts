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
import { useMemo } from 'react'
import { useTranslation } from 'react-i18next'

import { useStatus } from '@/hooks/use-status'
import { parseHeaderNavModulesFromStatus } from '@/lib/nav-modules'

export type TopNavLink = {
  title: string
  href: string
  disabled?: boolean
  requiresAuth?: boolean
  external?: boolean
}

export type DocsLink = {
  href: string
  external: boolean
}

/**
 * Where the docs entry points: the docs link configured for the site when
 * there is one (it may live on another site), otherwise the docs page of
 * this site. `null` when the docs module is switched off.
 */
export function useDocsLink(): DocsLink | null {
  const { status } = useStatus()

  const modules = parseHeaderNavModulesFromStatus(
    status as Record<string, unknown> | null
  )
  if (modules.docs === false) return null

  const configuredDocsLink = (status?.docs_link as string | undefined)?.trim()
  if (!configuredDocsLink) return { href: '/docs', external: false }

  return {
    href: configuredDocsLink,
    external: /^https?:\/\//i.test(configuredDocsLink),
  }
}

/**
 * Generate top navigation links based on HeaderNavModules configuration from backend /api/status
 * Backend format example (stringified JSON):
 * {
 *   home: true,
 *   console: true,
 *   pricing: { enabled: true, requireAuth: false },
 *   docs: true,
 *   about: true
 * }
 *
 * The `pricing` entry has no link here: the model catalog is a console
 * sub-page reached from the sidebar, and the entry only switches it on or off.
 * A `rankings` entry left in an older configuration is ignored as well; the
 * rankings page has been removed.
 */
export function useTopNavLinks(): TopNavLink[] {
  const { t } = useTranslation()
  const { status } = useStatus()
  const docsLink = useDocsLink()

  // Parse HeaderNavModules
  const modules = useMemo(() => {
    return parseHeaderNavModulesFromStatus(
      status as Record<string, unknown> | null
    )
  }, [status])

  const links: TopNavLink[] = []

  // Home
  if (modules?.home !== false) {
    links.push({ title: t('Home'), href: '/' })
  }

  // Console -> /dashboard (new console path)
  if (modules?.console !== false) {
    links.push({ title: t('Console'), href: '/dashboard' })
  }

  // Docs (supports external links or internal paths)
  if (docsLink) {
    links.push({
      title: t('Docs'),
      href: docsLink.href,
      external: docsLink.external || undefined,
    })
  }

  // About
  if (modules?.about !== false) {
    links.push({ title: t('About'), href: '/about' })
  }

  return links
}
