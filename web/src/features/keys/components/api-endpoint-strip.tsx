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
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'
import { useStatus } from '@/hooks/use-status'

/**
 * Always-visible endpoint strip above the key table, mirroring the reference
 * console: the OpenAI-compatible base URL and the Anthropic-compatible origin,
 * each with a copy button.
 */
export function ApiEndpointStrip() {
  const { t } = useTranslation()
  const { status } = useStatus()
  const configured =
    typeof status?.server_address === 'string' &&
    status.server_address.trim() !== ''
      ? status.server_address.trim().replace(/\/+$/, '')
      : window.location.origin
  const endpoints = [
    { label: t('OpenAI Compatible'), url: `${configured}/v1` },
    { label: t('Anthropic Compatible'), url: configured },
  ]

  return (
    <div className='mb-3 flex flex-wrap items-center gap-2 text-xs'>
      {endpoints.map((endpoint) => (
        <span
          key={endpoint.url}
          className='border-border bg-muted/40 inline-flex min-w-0 items-center gap-2 rounded-full border py-1 pr-1 pl-3'
        >
          <span className='text-muted-foreground shrink-0'>
            {endpoint.label}
          </span>
          <code className='text-foreground truncate font-mono text-[11px]'>
            {endpoint.url}
          </code>
          <CopyButton
            value={endpoint.url}
            variant='ghost'
            size='icon'
            className='text-muted-foreground size-6 shrink-0'
          />
        </span>
      ))}
    </div>
  )
}
