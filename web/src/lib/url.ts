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
import type { StatusData } from '@/lib/status-query'

/** Validate before URL silently resolves dot segments, empty credentials or abbreviated IPs. */
function parseApiAddress(
  value: unknown
): { raw: string; origin: string } | null {
  if (typeof value !== 'string') return null
  const raw = value.trim()
  const match =
    /^https?:\/\/([a-z0-9.-]+|\[[a-f0-9:.]+\])(?::[1-9]\d{0,4})?(\/[a-z0-9._~/-]*)?$/i.exec(
      raw
    )
  if (!match) return null
  const hostname = match[1].toLowerCase()
  const path = match[2] ?? ''
  if (path.includes('//') || /\/\.{1,2}(?:\/|$)/.test(path)) return null

  try {
    const url = new URL(raw)
    if (!hostname.startsWith('[')) {
      if (hostname !== url.hostname || hostname.length > 253) return null
      if (
        !hostname
          .split('.')
          .every((label) =>
            /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(label)
          )
      ) {
        return null
      }
    }
    return { raw, origin: url.origin }
  } catch {
    return null
  }
}

export function getSafeApiAddress(
  value: unknown,
  mode: 'public' | 'legacy' = 'public'
): string {
  const parsed = parseApiAddress(value)
  if (!parsed) return ''
  const url = new URL(parsed.raw)
  // Existing ServerAddress and api_info deployments can use a LAN host
  // over HTTP, a reverse-proxy prefix, or an already-versioned endpoint.
  if (mode === 'public') {
    if (url.pathname !== '' && url.pathname !== '/') return ''
    if (
      url.protocol === 'http:' &&
      url.hostname !== 'localhost' &&
      url.hostname !== '[::1]' &&
      !/^127\.\d+\.\d+\.\d+$/.test(url.hostname)
    ) {
      return ''
    }
    return parsed.origin
  }
  return parsed.raw
}

export type ApiAddresses = {
  publicApiBaseUrl: string
  serverAddress: string
  baseUrl: string
  siteUrl: string
  canExport: boolean
}

/** Only pass a server-backed query result when exporting credentials. */
export function resolveApiAddresses(
  status: StatusData | null | undefined
): ApiAddresses {
  const raw = status?.public_api_base_url
  const publicApiBaseUrl = getSafeApiAddress(raw)
  const serverAddress = getSafeApiAddress(status?.server_address, 'legacy')
  const origin =
    typeof window === 'undefined'
      ? 'https://api.example.com'
      : window.location.origin
  const siteUrl = serverAddress || origin
  const baseUrl = publicApiBaseUrl || siteUrl.replace(/\/+$/, '')
  // An invalid explicit setting must never silently select another host for a key.
  const configured = raw != null && raw !== ''
  const canExport = Boolean(
    status &&
    (configured ? publicApiBaseUrl : !status.server_address || serverAddress)
  )
  return { publicApiBaseUrl, serverAddress, baseUrl, siteUrl, canExport }
}

/**
 * Returns true when an explicit public API gateway origin differs from the
 * site/control-plane origin (dual-domain split deployment).
 */
export function isDualDomainSplit(
  status: StatusData | null | undefined
): boolean {
  const { publicApiBaseUrl, siteUrl } = resolveApiAddresses(status)
  if (!publicApiBaseUrl) return false
  try {
    return new URL(publicApiBaseUrl).origin !== new URL(siteUrl).origin
  } catch {
    return false
  }
}

/**
 * Returns an absolute HTTP(S) URL or an empty string. Values that reach an
 * anchor or window.open must pass through this check so a stored
 * `javascript:` or `data:` link cannot execute.
 */
export function getSafeHttpUrl(raw: string | null | undefined): string {
  if (!raw) return ''
  try {
    const parsed = new URL(raw.trim())
    if (parsed.protocol === 'https:' || parsed.protocol === 'http:') {
      return parsed.toString()
    }
  } catch {
    return ''
  }
  return ''
}
