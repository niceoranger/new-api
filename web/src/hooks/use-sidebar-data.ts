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
import {
  Activity,
  Box,
  Boxes,
  CreditCard,
  Dices,
  FileCheck2,
  FlaskConical,
  Gift,
  Key,
  LayoutDashboard,
  LayoutList,
  LifeBuoy,
  PlugZap,
  Radar,
  Radio,
  Receipt,
  ScrollText,
  ServerCog,
  Settings,
  ShieldCheck,
  Ticket,
  User,
  Users,
  Wallet,
  Workflow,
} from 'lucide-react'
import { useTranslation } from 'react-i18next'

import type { SidebarBadges, SidebarData } from '@/components/layout/types'
import { useStatus } from '@/hooks/use-status'
import { getModuleAccessFromStatus } from '@/lib/nav-modules'
import { ROLE } from '@/lib/roles'

/**
 * Root navigation groups for the application sidebar.
 *
 * These are shown when the URL does not match any nested sidebar view
 * registered in `layout/lib/sidebar-view-registry.ts`.
 */
export function useSidebarData(badges: SidebarBadges = {}): SidebarData {
  const { t } = useTranslation()
  const { status } = useStatus()

  // The model catalog shares the header "pricing" module switch: turning the
  // module off closes `/api/pricing`, so its sidebar entry goes away too.
  const modelListEnabled = getModuleAccessFromStatus(status, 'pricing').enabled

  return {
    navGroups: [
      // Admin tools lead the navigation. The group is filtered out for
      // regular users, whose sidebar still opens with the account entries.
      {
        id: 'admin',
        title: t('Admin'),
        items: [
          {
            title: t('Channels'),
            url: '/channels',
            icon: Radio,
          },
          {
            title: t('Account pool'),
            url: '/pool',
            icon: Boxes,
          },
          {
            title: t('Models'),
            url: '/models/metadata',
            icon: Box,
          },
          {
            title: t('Users'),
            url: '/users',
            icon: Users,
          },
          {
            title: t('Redemption Codes'),
            url: '/redemption-codes',
            icon: Ticket,
          },
          {
            title: t('Subscriptions'),
            url: '/subscriptions',
            icon: CreditCard,
          },
          {
            title: t('System Info'),
            url: '/system-info',
            icon: ServerCog,
            requiredRole: ROLE.SUPER_ADMIN,
          },
          {
            title: t('Plugins'),
            url: '/task-plugins',
            icon: PlugZap,
            requiredRole: ROLE.SUPER_ADMIN,
          },
          {
            title: t('Request processing'),
            url: '/request-processing',
            icon: Workflow,
            requiredRole: ROLE.SUPER_ADMIN,
          },
          {
            title: t('System Settings'),
            url: '/system-settings/site',
            activeUrls: ['/system-settings'],
            icon: Settings,
            requiredRole: ROLE.SUPER_ADMIN,
            // Model pricing lives in System Settings.
            badge: badges.modelPricing,
          },
        ],
      },
      {
        id: 'chat',
        title: t('Account information'),
        items: [
          {
            title: t('Dashboard Overview'),
            url: '/dashboard/overview',
            icon: Activity,
          },
        ],
      },
      {
        id: 'general',
        title: t('General'),
        items: [
          {
            title: t('Dashboard'),
            url: '/dashboard/models',
            icon: LayoutDashboard,
          },
          {
            title: t('API Keys'),
            url: '/keys',
            icon: Key,
          },
          {
            title: t('Logs'),
            icon: ScrollText,
            // Task Logs also owns the drawing section of the same page.
            activeUrls: ['/usage-logs/drawing'],
            items: [
              {
                title: t('Usage Logs'),
                url: '/usage-logs/common',
              },
              {
                title: t('Audit Logs'),
                url: '/usage-logs/audit',
              },
              {
                title: t('Task Logs'),
                url: '/usage-logs/task',
                activeUrls: ['/usage-logs/drawing'],
                configUrls: ['/usage-logs/drawing', '/usage-logs/task'],
              },
            ],
          },
          ...(modelListEnabled
            ? [{ title: t('Model List'), url: '/pricing', icon: LayoutList }]
            : []),
          {
            title: t('Channel Status'),
            url: '/channel-status',
            icon: Activity,
          },
          {
            title: t('Model Monitor'),
            url: '/model-monitor',
            icon: Radar,
          },
          {
            title: t('Playground'),
            url: '/playground',
            icon: FlaskConical,
          },
        ],
      },
      {
        id: 'personal',
        title: t('Personal'),
        items: [
          {
            title: t('Wallet'),
            url: '/wallet',
            icon: Wallet,
          },
          {
            title: t('My Orders'),
            url: '/orders',
            icon: Receipt,
          },
          {
            title: t('Affiliate'),
            url: '/affiliate',
            icon: Gift,
          },
          {
            title: t('Support Tickets'),
            url: '/tickets',
            icon: LifeBuoy,
          },
          {
            title: t('Daily Lottery'),
            url: '/lottery',
            icon: Dices,
          },
          {
            title: t('Invoice Requests'),
            url: '/invoices',
            icon: FileCheck2,
          },
          {
            title: t('Profile'),
            url: '/profile',
            icon: User,
          },
          {
            title: t('Security & Access'),
            url: '/security',
            icon: ShieldCheck,
          },
        ],
      },
    ],
  }
}
