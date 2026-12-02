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
import { getLobeIcon } from '@/lib/lobe-icon'

import { ECOSYSTEM_PROVIDERS, HOME_WIDE_CONTAINER } from '../../constants'

/** Logo strip under the hero metrics: upstream brands the gateway aggregates */
export function ProviderBand() {
  return (
    <div className='bg-card border-y'>
      <ul
        className={`${HOME_WIDE_CONTAINER} flex flex-wrap items-center justify-center gap-x-8 gap-y-2 py-5 md:justify-between md:gap-4`}
      >
        {ECOSYSTEM_PROVIDERS.map((provider) => (
          <li
            key={provider.name}
            className='text-muted-foreground inline-flex items-center gap-1.5 text-[14px] font-medium whitespace-nowrap md:text-[15px]'
          >
            <span className='opacity-75 grayscale'>
              {getLobeIcon(provider.icon, 22)}
            </span>
            <span>{provider.name}</span>
          </li>
        ))}
      </ul>
    </div>
  )
}
