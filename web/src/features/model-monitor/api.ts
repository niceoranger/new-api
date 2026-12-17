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
import { api } from '@/lib/api'
import { requireServerSuccess } from '@/lib/server-error-message'

import type { Catalog, Config } from './lib/pelican-config'

export type Sample = {
  status:
    | 'queued'
    | 'running'
    | 'complete'
    | 'failed'
    | 'timeout'
    | 'incomplete'
    | 'cancelled'
    | 'unsafe'
    | 'too_large'
  score?: number
  checked_at: number
  latency_ms: number
}

export type PelicanRow = Sample & {
  group: string
  model: string
  mode: Config['mode']
  verdict: 'baseline' | 'stable' | 'watch' | 'suspect' | 'unknown'
  baseline?: number
  checks?: string[]
  stale: boolean
  art_id?: string
  art_at?: number
  history: Sample[]
}

export type Snapshot = { running: boolean; rows: PelicanRow[] }

// A check the relay upstream published. It says whether the drawing was
// generated and, if so, whether it still equals the checksum recorded for the
// model.
export type UpstreamCheck = {
  id?: string
  model: string
  reasoning_effort: string
  generation_status: string
  checksum_status: string
  completed_at: number
  duration_ms: number
  error?: string
}

export type UpstreamMonitor = {
  id: number
  group: string
  mode: string
  enabled: boolean
  // How many records the upstream keeps for the group.
  total: number
  models: UpstreamCheck[]
}

export type UpstreamSnapshot = {
  source: { name: string; url: string }
  fetched_at: number
  stale: boolean
  monitors: UpstreamMonitor[]
}

// One page of a group's records, newest first. The cursor asks for the records
// older than this page.
export type UpstreamRecordsPage = {
  items: UpstreamCheck[]
  has_more: boolean
  next_at?: string
  next_id?: string
}

export type UpstreamRecordsCursor = {
  before_at?: string
  before_id?: string
}

export type RetryRound = {
  task_id: string
  group: string
  mode: Config['mode']
  models: string[]
}

export type AdminState = {
  catalog: Catalog
  schedule: Config
  active_id?: string
  retry: RetryRound[]
  next_at?: number
  prompt: string
}

export type PelicanAction =
  | { action: 'run'; body: Omit<Config, 'interval_minutes' | 'enabled'> }
  | { action: 'schedule'; body: Config }
  | { action: 'stop'; body: { task_id: string } }
  | { action: 'retry'; body: { task_id: string; models: string[] } }

type Result<T> = { success: boolean; message?: string; data: T }

export async function getPelican<T>(
  path: string,
  signal: AbortSignal,
  params?: Pick<PelicanRow, 'group' | 'model' | 'mode'>
): Promise<T> {
  const { data } = await api.get<Result<T>>(`/api/pelican${path}`, {
    signal,
    params,
    disableDuplicate: true,
  })
  return requireServerSuccess(data).data
}

// An <img> request cannot carry the dashboard token, so a drawing is fetched
// through the shared client like other gateway images.
export async function getPelicanUpstreamArt(
  id: string,
  signal: AbortSignal,
  animated = false
): Promise<Blob | null> {
  const response = await api.get<Blob>(
    `/api/pelican/upstream/art/${encodeURIComponent(id)}`,
    {
      params: animated ? { animated: 1 } : undefined,
      responseType: 'blob',
      signal,
      disableDuplicate: true,
      skipErrorHandler: true,
      skipBusinessError: true,
    }
  )
  return response.data.type.startsWith('image/') ? response.data : null
}

export async function getPelicanUpstreamRecords(
  params: UpstreamRecordsCursor & { monitor: number; model?: string },
  signal: AbortSignal
): Promise<UpstreamRecordsPage> {
  const { data } = await api.get<Result<UpstreamRecordsPage>>(
    '/api/pelican/upstream/records',
    { params, signal, disableDuplicate: true }
  )
  return requireServerSuccess(data).data
}

export async function updatePelican(request: PelicanAction): Promise<void> {
  const path = `/api/pelican/${request.action}`
  const response =
    request.action === 'schedule'
      ? await api.put(path, request.body)
      : await api.post(path, request.body)
  requireServerSuccess(response.data)
}
