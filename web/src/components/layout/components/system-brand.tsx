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
import { useTranslation } from 'react-i18next'

import {
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
} from '@/components/ui/sidebar'
import { useStatus } from '@/hooks/use-status'
import { useSystemConfig } from '@/hooks/use-system-config'
import { DEFAULT_SYSTEM_NAME } from '@/lib/constants'

type SystemBrandProps = {
  defaultName?: string
}

/**
 * System brand at the top of the sidebar: the current system logo and name,
 * with the host of the site underneath. It narrows to the logo in
 * icon-collapsed mode. Clicking navigates back home (/).
 */
export function SystemBrand(props: SystemBrandProps) {
  const { t } = useTranslation()
  const { status } = useStatus()
  const { logo } = useSystemConfig()

  const name = status?.system_name || props.defaultName || DEFAULT_SYSTEM_NAME
  // The configured server address names the site; the host of the current
  // page stands in while the status has not arrived or has no address.
  const address =
    typeof status?.server_address === 'string'
      ? status.server_address.trim()
      : ''
  let site = window.location.host
  if (address) {
    try {
      const withScheme = /^[a-z][a-z\d+.-]*:\/\//i.test(address)
        ? address
        : `https://${address}`
      site = new URL(withScheme).host || site
    } catch {
      // An address that does not parse leaves the host of the current page.
    }
  }

  return (
    <SidebarMenu>
      <SidebarMenuItem>
        <SidebarMenuButton
          size='lg'
          tooltip={t('Go to home')}
          render={<Link to='/' aria-label={t('Go to home')} />}
        >
          <div className='flex aspect-square size-8 items-center justify-center overflow-hidden rounded-lg'>
            <img
              src={logo}
              alt={t('Logo')}
              className='size-full rounded-lg object-cover'
            />
          </div>
          <div className='grid flex-1 text-start text-sm leading-tight group-data-[collapsible=icon]:hidden'>
            <span className='truncate font-semibold'>{name}</span>
            <span className='truncate text-xs'>{site}</span>
          </div>
        </SidebarMenuButton>
      </SidebarMenuItem>
    </SidebarMenu>
  )
}
