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
import { Link } from '@tanstack/react-router'
import { BookOpen } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { ConfigDrawer } from '@/components/config-drawer'
import { LanguageSwitcher } from '@/components/language-switcher'
import { NotificationPopover } from '@/components/notification-popover'
import { ProfileDropdown } from '@/components/profile-dropdown'
import { Search } from '@/components/search'
import { ThemeSwitch } from '@/components/theme-switch'
import { Button } from '@/components/ui/button'
import { useHeaderTitleSlot } from '@/context/header-title-provider'
import { useNotifications } from '@/hooks/use-notifications'
import { useDocsLink, useTopNavLinks } from '@/hooks/use-top-nav-links'

import { defaultTopNavLinks } from '../config/top-nav.config'
import type { TopNavLink } from '../types'
import { Header } from './header'
import { HeaderBalance } from './header-balance'
import { TopNav } from './top-nav'

/**
 * Header of the console: the title of the current page on the left, the
 * account controls on the right.
 *
 * @example
 * // Basic usage
 * <AppHeader />
 *
 * @example
 * // Custom navigation links
 * <AppHeader navLinks={customLinks} />
 *
 * @example
 * // Hide navigation bar and search box
 * <AppHeader showTopNav={false} showSearch={false} />
 *
 * @example
 * // Fully customize left and right content
 * <AppHeader
 *   leftContent={<CustomLeft />}
 *   rightContent={<CustomRight />}
 * />
 */
type AppHeaderProps = {
  /**
   * Custom navigation links, uses default global navigation or dynamically generated from backend if not provided
   */
  navLinks?: TopNavLink[]
  /**
   * Whether to show top navigation bar
   * @default true
   */
  showTopNav?: boolean
  /**
   * Content after the page title
   */
  leftContent?: React.ReactNode
  /**
   * Whether to show search box
   * @default true
   */
  showSearch?: boolean
  /**
   * Custom right content, overrides default right content if provided
   */
  rightContent?: React.ReactNode
  /**
   * Whether to show notification button
   * @default true
   */
  showNotifications?: boolean
  /**
   * Whether to offer the theme settings drawer from the theme menu
   * @default true
   */
  showConfigDrawer?: boolean
  /**
   * Whether to show profile dropdown
   * @default true
   */
  showProfileDropdown?: boolean
}

export function AppHeader({
  navLinks = defaultTopNavLinks,
  showTopNav = true,
  leftContent,
  showSearch = true,
  rightContent,
  showNotifications = true,
  showConfigDrawer = true,
  showProfileDropdown = true,
}: AppHeaderProps) {
  const { t } = useTranslation()
  // Prioritize dynamically generated links from backend
  const dynamicLinks = useTopNavLinks()
  const links = dynamicLinks.length > 0 ? dynamicLinks : navLinks
  const docsLink = useDocsLink()
  const titleSlot = useHeaderTitleSlot()
  const [appearanceSettingsOpen, setAppearanceSettingsOpen] = useState(false)

  // Notifications hook
  const notifications = useNotifications()

  return (
    <Header>
      {/* Hosts the title of the current page, see `PageTitle`. */}
      <div
        ref={titleSlot?.setContainer}
        className='flex min-w-0 flex-1 items-center'
      />

      {leftContent ? (
        <div className='ms-2 flex items-center'>{leftContent}</div>
      ) : null}

      {rightContent ?? (
        <div className='ms-auto flex shrink-0 items-center gap-1 sm:gap-2'>
          {showTopNav && (
            <div className='me-1 hidden lg:block'>
              <TopNav links={links} />
            </div>
          )}
          {showSearch && (
            <Search className='bg-card/80 hover:bg-card border-border text-muted-foreground w-8 flex-none [&>span]:hidden sm:[&>span]:inline' />
          )}
          <ThemeSwitch
            onOpenAppearanceSettings={
              showConfigDrawer
                ? () => setAppearanceSettingsOpen(true)
                : undefined
            }
          />
          {showNotifications && (
            <NotificationPopover
              open={notifications.popoverOpen}
              onOpenChange={notifications.setPopoverOpen}
              unreadCount={notifications.unreadCount}
              activeTab={notifications.activeTab}
              onTabChange={notifications.setActiveTab}
              notice={notifications.notice}
              announcements={notifications.announcements}
              loading={notifications.loading}
            />
          )}
          {docsLink && (
            <Button
              variant='ghost'
              className='hidden sm:inline-flex'
              render={
                docsLink.external ? (
                  <a
                    href={docsLink.href}
                    target='_blank'
                    rel='noopener noreferrer'
                  />
                ) : (
                  <Link to={docsLink.href} />
                )
              }
            >
              <BookOpen aria-hidden='true' />
              {t('Tutorials')}
            </Button>
          )}
          <LanguageSwitcher variant='code' />
          <HeaderBalance />
          {showProfileDropdown && <ProfileDropdown showDetails />}
          {showConfigDrawer && (
            <ConfigDrawer
              open={appearanceSettingsOpen}
              onOpenChange={setAppearanceSettingsOpen}
            />
          )}
        </div>
      )}
    </Header>
  )
}
