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
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { createInstance } from 'i18next'
import { I18nextProvider } from 'react-i18next'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import en from '@/i18n/locales/en.json'
import zh from '@/i18n/locales/zh.json'
import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { ModelMonitor } from '..'
import type {
  PelicanRow,
  Snapshot,
  UpstreamCheck,
  UpstreamRecordsCursor,
  UpstreamSnapshot,
} from '../api'
import { PelicanPanel } from '../components/PelicanPanel'
import { PelicanUpstreamImage } from '../components/PelicanUpstreamImage'

const auth = useAuthStore.getState().auth
const checked = 1771776000
const drawing =
  '<svg xmlns="http://www.w3.org/2000/svg"><text>pelican #1</text></svg>'
const row: PelicanRow = {
  model: 'alpha',
  group: 'main',
  mode: 'chat',
  status: 'complete',
  verdict: 'watch',
  score: 2,
  baseline: 4.5,
  checks: ['canvas', 'wheels'],
  checked_at: checked,
  latency_ms: 1234,
  stale: false,
  art_id: 'new',
  art_at: checked,
  history: [
    { status: 'complete', score: 4, latency_ms: 155, checked_at: checked - 60 },
  ],
}
const upstreamChecked = checked + 300
const upstreamSnapshot: UpstreamSnapshot = {
  source: { name: '吉吉 API', url: 'https://www.jiji.cc/extension/pelican' },
  fetched_at: checked,
  stale: false,
  monitors: [
    {
      id: 2,
      group: 'relay-pro',
      mode: 'responses',
      enabled: true,
      models: [
        {
          id: 'pc-astra',
          model: 'up-astra',
          reasoning_effort: 'low',
          generation_status: 'success',
          checksum_status: 'matched',
          completed_at: upstreamChecked,
          duration_ms: 2345,
        },
        {
          id: 'pc-sol',
          model: 'up-sol',
          reasoning_effort: 'high',
          generation_status: 'failed',
          checksum_status: 'pending',
          completed_at: upstreamChecked + 60,
          duration_ms: 3456,
          error: 'Upstream request rejected',
        },
        {
          id: 'pc-mid',
          model: 'up-mid',
          reasoning_effort: 'medium',
          generation_status: 'success',
          checksum_status: 'mismatched',
          completed_at: upstreamChecked + 120,
          duration_ms: 4567,
        },
        {
          id: 'pc-late',
          model: 'up-late',
          reasoning_effort: 'low',
          generation_status: 'success',
          checksum_status: 'pending',
          completed_at: upstreamChecked + 180,
          duration_ms: 5678,
        },
      ],
      total: 4041,
    },
    {
      id: 7,
      group: 'relay-paused',
      mode: 'responses',
      enabled: false,
      total: 44,
      models: [],
    },
  ],
}
// The source lists the records of a group newest first, a few at a time, and
// answers each request for older ones with the next cursor.
const olderRecord = (
  id: string,
  model: string,
  minutes: number
): UpstreamCheck => ({
  id,
  model,
  reasoning_effort: 'low',
  generation_status: 'success',
  checksum_status: 'matched',
  completed_at: upstreamChecked - minutes * 60,
  duration_ms: 1500,
})
const recordsPage = (
  items: UpstreamCheck[],
  hasMore = false,
  next?: [string, string]
) => ({ items, has_more: hasMore, next_at: next?.[0], next_id: next?.[1] })
let client: QueryClient
let snapshot: Snapshot
let upstream: UpstreamSnapshot | 'error'
let recordsError: boolean
// Whether the second page of the first group fails in the current test.
let failCursorPage: boolean
// Record ids whose drawing cannot be loaded in the current test.
let brokenArt: Set<string>
const createObjectURL = vi.fn((_blob: Blob) => 'blob:drawing')
const revokeObjectURL = vi.fn()

function signIn(id: number, role: number) {
  useAuthStore.setState({
    auth: { ...auth, user: { id, username: `user-${id}`, role } },
  })
}

function page() {
  return (
    <QueryClientProvider client={client}>
      <ModelMonitor />
    </QueryClientProvider>
  )
}

function checks() {
  return (
    <QueryClientProvider client={client}>
      <PelicanPanel userId={1} isRoot={false} />
    </QueryClientProvider>
  )
}

// Older pages can contain another drawing with the same model and effort.
async function latestUpstreamTile(container: HTMLElement, title: string) {
  const [label] = await within(container).findAllByTitle(title)
  const tile = label.closest('li')
  if (!tile) throw new Error(`no record titled ${title}`)
  return within(tile)
}

beforeEach(() => {
  // Base UI checks for animations before measuring its viewport in jsdom.
  if ('getAnimations' in HTMLElement.prototype) return
  Object.defineProperty(HTMLElement.prototype, 'getAnimations', {
    configurable: true,
    value: () => [],
  })
  return () => {
    Reflect.deleteProperty(HTMLElement.prototype, 'getAnimations')
  }
})

beforeEach(() => {
  client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  })
  snapshot = { running: false, rows: [row] }
  upstream = upstreamSnapshot
  recordsError = false
  failCursorPage = false
  brokenArt = new Set()
  Object.defineProperty(URL, 'createObjectURL', {
    configurable: true,
    writable: true,
    value: createObjectURL,
  })
  Object.defineProperty(URL, 'revokeObjectURL', {
    configurable: true,
    writable: true,
    value: revokeObjectURL,
  })
  signIn(1, ROLE.USER)
  vi.spyOn(api, 'post').mockRejectedValue(new Error('Unexpected model call'))
  vi.spyOn(api, 'put').mockRejectedValue(
    new Error('Unexpected configuration change')
  )
  vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    if (url === '/api/pelican') {
      return { data: { success: true, data: snapshot } }
    }
    if (url === '/api/pelican/upstream') {
      if (upstream === 'error') {
        return { data: { success: false, message: 'Upstream unavailable' } }
      }
      return { data: { success: true, data: upstream } }
    }
    if (url === '/api/pelican/upstream/records') {
      if (recordsError || upstream === 'error') {
        return { data: { success: false, message: 'Records unavailable' } }
      }
      const params = (config?.params ?? {}) as RecordRequestParams
      const { monitor, model, before_at } = params
      const newest =
        upstream.monitors.find((group) => group.id === monitor)?.models ?? []
      if (monitor === 7 || model) {
        return {
          data: {
            success: true,
            data: recordsPage(
              newest.filter((check) => !model || check.model === model)
            ),
          },
        }
      }
      if (before_at === 'cursor-2') {
        return {
          data: {
            success: true,
            data: recordsPage([olderRecord('pc-late-old', 'up-late', 30)]),
          },
        }
      }
      if (before_at === 'cursor-1') {
        if (failCursorPage) {
          return { data: { success: false, message: 'Records unavailable' } }
        }
        return {
          data: {
            success: true,
            data: recordsPage(
              [
                olderRecord('pc-astra-old', 'up-astra', 10),
                olderRecord('pc-mid-old', 'up-mid', 20),
              ],
              true,
              ['cursor-2', 'pc-mid-old']
            ),
          },
        }
      }
      return {
        data: {
          success: true,
          data: recordsPage(newest, true, ['cursor-1', 'pc-late']),
        },
      }
    }
    if (url.startsWith('/api/pelican/upstream/art/')) {
      const id = decodeURIComponent(
        url.slice('/api/pelican/upstream/art/'.length)
      )
      if (brokenArt.has(id)) {
        // The gateway answers a drawing it cannot provide with an error envelope.
        return {
          data: new Blob(['{"success":false}'], { type: 'application/json' }),
        }
      }
      return { data: new Blob([`drawing of ${id}`], { type: 'image/webp' }) }
    }
    if (url.startsWith('/api/pelican/art/')) {
      return { data: { success: true, data: { svg: drawing } } }
    }
    throw new Error(url)
  })
})

afterEach(() => {
  cleanup()
  client.clear()
  useAuthStore.setState({ auth })
  Reflect.deleteProperty(URL, 'createObjectURL')
  Reflect.deleteProperty(URL, 'revokeObjectURL')
  vi.useRealTimers()
  vi.restoreAllMocks()
  vi.unstubAllGlobals()
})

it('shows only upstream results before and after switching to an admin', async () => {
  async function expectOnlyUpstreamResults() {
    const panel = screen.getByRole('region', { name: 'Pelican test' })
    expect(await within(panel).findByTitle('up-sol · high')).toBeVisible()
    expect(
      screen.queryByRole('heading', { name: 'modelMonitor.windowHint' })
    ).not.toBeInTheDocument()
    expect(screen.queryByText('modelMonitor.empty')).not.toBeInTheDocument()
    expect(screen.queryByRole('table')).not.toBeInTheDocument()
    expect(
      screen.queryByRole('region', { name: 'Pelican checks' })
    ).not.toBeInTheDocument()
    expect(screen.queryByRole('article')).not.toBeInTheDocument()
  }

  render(page())
  await expectOnlyUpstreamResults()
  act(() => signIn(2, ROLE.ADMIN))
  await expectOnlyUpstreamResults()
  expect(
    screen.queryByRole('button', { name: 'Run now' })
  ).not.toBeInTheDocument()
  const requested = vi.mocked(api.get).mock.calls.map(([url]) => url)
  expect(requested).not.toContain('/api/channels/model-status')
  expect(requested).not.toContain('/api/pelican')
  expect(requested).not.toContain('/api/pelican/admin')
  expect(api.post).not.toHaveBeenCalled()
  expect(api.put).not.toHaveBeenCalled()
})

it('shows failed checks and retries without calling the model', async () => {
  vi.mocked(api.get).mockImplementationOnce(async () => ({
    data: { success: false, message: 'Checks unavailable' },
  }))
  render(checks())
  expect(await screen.findByText('Checks unavailable')).toBeVisible()
  await userEvent.click(screen.getByRole('button', { name: 'Retry' }))
  expect(await screen.findByText('alpha')).toBeVisible()
  expect(api.post).not.toHaveBeenCalled()
})

it('polls after three seconds during a run and fifteen seconds once idle', async () => {
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
  snapshot = { running: true, rows: [] }
  render(checks())
  await screen.findAllByText('Running')
  snapshot = { running: false, rows: [row] }
  await act(() => vi.advanceTimersByTimeAsync(3000))
  await screen.findByText('Idle')
  snapshot = { running: false, rows: [] }
  await act(() => vi.advanceTimersByTimeAsync(14999))
  expect(screen.getByText('alpha')).toBeVisible()
  await act(() => vi.advanceTimersByTimeAsync(1))
  expect(await screen.findByText('No checks yet')).toBeVisible()
})

it('hides current scores for stale and failed results and retains a fresh score of zero', async () => {
  snapshot.rows = [
    { ...row, verdict: 'stable', stale: true },
    { ...row, model: 'failed', verdict: 'stable', status: 'timeout' },
    {
      ...row,
      model: 'very-long-model-name-which-must-wrap-at-narrow-widths',
      verdict: 'suspect',
      score: 0,
      checks: undefined,
    },
  ]
  render(checks())
  const [stale, failed, suspect] = await screen.findAllByRole('article')
  expect(stale).toHaveTextContent('Stale')
  expect(failed).toHaveTextContent('Task timed out')
  expect(screen.queryByText('Stable')).not.toBeInTheDocument()
  expect(screen.queryByText('2 / 6')).not.toBeInTheDocument()
  expect(suspect).toHaveTextContent('Possible quality drop')
  expect(suspect).toHaveTextContent('0 / 6')
  expect(within(suspect).getByRole('heading')).toHaveClass('wrap-anywhere')
  await userEvent.click(within(suspect).getByRole('button'))
  const dialog = within(await screen.findByRole('dialog'))
  expect(dialog.getAllByText('Failed')).toHaveLength(6)
})

it('compares the last good drawings only on demand and identifies the older one by timestamp', async () => {
  const user = userEvent.setup()
  snapshot.rows = [
    row,
    {
      ...row,
      group: 'backup',
      mode: 'responses',
      status: 'failed',
      art_id: 'old/1',
      art_at: checked - 60,
    },
  ]
  render(checks())
  const primary = await screen.findByRole('article', { name: /main/ })
  within(primary).getByRole('button', { name: 'Compare checks' }).focus()
  await user.keyboard('{Enter}')
  const dialog = within(await screen.findByRole('dialog'))
  await user.selectOptions(
    dialog.getByLabelText('Compare with'),
    dialog.getByRole('option', { name: /backup/ })
  )
  expect(dialog.getAllByRole('table')).toHaveLength(2)
  expect(dialog.getByRole('table', { name: /backup/ })).toHaveTextContent(
    new Date((checked - 60) * 1000).toLocaleString('en')
  )
  expect(dialog.getByText('Wheels')).toHaveTextContent('Passed')
  expect(dialog.getByText('Loop')).toHaveTextContent('Failed')
  // The drawings of this site's own checks stay unloaded until asked for.
  expect(
    vi
      .mocked(api.get)
      .mock.calls.some(([url]) => url.startsWith('/api/pelican/art/'))
  ).toBe(false)
  const toggle = dialog.getByRole('switch', { name: 'Show preview' })
  expect(toggle).not.toBeChecked()
  await user.click(toggle)
  const older = await dialog.findByRole('img', { name: /Previous drawing/ })
  expect(older).toHaveAttribute(
    'src',
    `data:image/svg+xml;charset=utf-8,${encodeURIComponent(drawing)}`
  )
  expect(
    await dialog.findByRole('img', { name: /Last successful check/ })
  ).toBeVisible()
  expect(dialog.getByText(/Previous drawing/)).toHaveTextContent(
    new Date((checked - 60) * 1000).toLocaleString('en')
  )
  expect(dialog.queryByText('pelican #1')).not.toBeInTheDocument()
  expect(api.get).toHaveBeenCalledWith(
    '/api/pelican/art/old%2F1',
    expect.objectContaining({
      params: { group: 'backup', model: 'alpha', mode: 'responses' },
    })
  )
  await user.click(toggle)
  expect(dialog.queryAllByRole('img')).toHaveLength(0)
  expect(api.post).not.toHaveBeenCalled()
  expect(api.put).not.toHaveBeenCalled()
})

it('retries a failed image fetch without running the model or losing the history', async () => {
  const user = userEvent.setup()
  render(checks())
  await user.click(
    await screen.findByRole('button', { name: 'Compare checks' })
  )
  const dialog = within(await screen.findByRole('dialog'))
  vi.mocked(api.get).mockResolvedValueOnce({
    data: { success: false, message: 'Missing art' },
  })
  await user.click(dialog.getByRole('switch', { name: 'Show preview' }))
  expect(await dialog.findByText('Failed to load image')).toBeVisible()
  expect(dialog.getByRole('table')).toHaveTextContent('4 / 6')
  await user.click(dialog.getByRole('button', { name: 'Retry' }))
  expect(await dialog.findByRole('img')).toBeVisible()
  expect(api.post).not.toHaveBeenCalled()
})

it('labels upstream results with their source and never shows a failed or changed check as healthy', async () => {
  render(page())
  const panel = await screen.findByRole('region', { name: 'Pelican test' })
  const [pro, paused] = await within(panel).findAllByRole('listitem', {
    name: /Pelican test/,
  })
  expect(pro).toHaveTextContent('relay-pro')
  expect(pro).toHaveAttribute('data-card-hover', 'false')
  expect(paused).toHaveAttribute('data-card-hover', 'false')
  expect(within(paused).queryByText('Paused')).not.toBeInTheDocument()
  const failed = await latestUpstreamTile(pro, 'up-sol · high')
  expect(
    failed.getByText('Insufficient quota, generation failed.')
  ).toBeVisible()
  expect(
    failed.queryByText('Upstream request rejected')
  ).not.toBeInTheDocument()
  expect(
    within(pro).getAllByText('Insufficient quota, generation failed.')
  ).toHaveLength(1)
  expect(pro).toHaveTextContent('Matches baseline')
  expect(pro).toHaveTextContent('Insufficient quota, generation failed.')
  expect(pro).toHaveTextContent('Differs from baseline')
  // A changed drawing is a warning and a failed one an error, as on the
  // upstream's own page; a check not compared yet is not called either.
  const changed = await latestUpstreamTile(pro, 'up-mid · medium')
  expect(
    changed
      .getByText('Differs from baseline')
      .closest('[data-slot="status-badge"]')
  ).toHaveClass('text-warning')
  expect(
    failed
      .getByText('Insufficient quota, generation failed.')
      .closest('[data-slot="status-badge"]')
  ).toHaveClass('text-destructive')
  const pending = await latestUpstreamTile(pro, 'up-late · low')
  expect(pending.getByText('Pending')).toBeVisible()
  expect(pro).toHaveTextContent('4041 records')
  // Every record shows its drawing, loaded only when it scrolls into view.
  const astra = await latestUpstreamTile(pro, 'up-astra · low')
  const drawing = await astra.findByRole('img', { name: 'Drawing · up-astra' })
  expect(drawing).toHaveAttribute('src', 'blob:drawing')
  expect(drawing).toHaveAttribute('loading', 'lazy')
  expect(api.get).toHaveBeenCalledWith(
    '/api/pelican/upstream/art/pc-astra',
    expect.objectContaining({ responseType: 'blob' })
  )
  expect(revokeObjectURL).not.toHaveBeenCalled()
  expect(
    within(panel).getByRole('heading', { name: 'Pelican test' })
  ).toBeVisible()
  expect(panel).not.toHaveTextContent(
    /Published by the upstream|They describe its own accounts/
  )
  expect(panel).toHaveTextContent(
    `Data refreshed · ${new Date(checked * 1000).toLocaleString('en')}`
  )
  const link = within(panel).getByRole('link', { name: '吉吉 API' })
  expect(link).toHaveAttribute('href', 'https://www.jiji.cc/extension/pelican')
  expect(link).toHaveAttribute('target', '_blank')
  expect(link).toHaveAttribute('rel', expect.stringContaining('noopener'))
})

it('shows the larger Pelican test heading and the description below it in the selected language', async () => {
  upstream = { ...upstreamSnapshot, monitors: [] }
  const i18n = createInstance()
  await i18n.init({ lng: 'en', resources: { en, zhCN: zh } })
  render(<I18nextProvider i18n={i18n}>{page()}</I18nextProvider>)

  const panel = within(screen.getByRole('region', { name: 'Pelican test' }))
  await panel.findByText('No Pelican test results yet')
  const english =
    'At scheduled times, each account in turn uses the same prompt to generate an animation of a pelican riding a bicycle.'
  expect(
    panel.getByRole('heading', { level: 2, name: 'Pelican test' })
  ).toBeVisible()
  expect(panel.getByText(english)).toBeVisible()

  await act(async () => {
    await i18n.changeLanguage('zhCN')
  })
  const heading = panel.getByRole('heading', { level: 2, name: '鹈鹕测试' })
  const description = panel.getByText(
    '按计划定时用同一句提示词逐号生成鹈鹕骑行动画'
  )
  expect(heading).toBeVisible()
  expect(heading).toHaveClass('text-lg')
  expect(description).toBeVisible()
  expect(description).toAppearAfter(heading)
  expect(panel.queryByText(english)).not.toBeInTheDocument()
})

it('shows the Pelican test empty state when there are no monitors', async () => {
  upstream = { ...upstreamSnapshot, monitors: [] }
  render(page())
  expect(await screen.findByText('No Pelican test results yet')).toBeVisible()
})

it('marks upstream results as possibly outdated when the server serves its last copy', async () => {
  upstream = { ...upstreamSnapshot, stale: true }
  render(page())
  const panel = await screen.findByRole('region', { name: 'Pelican test' })
  expect(await within(panel).findByText('May be outdated')).toBeVisible()
  expect(within(panel).queryByText('Up to date')).not.toBeInTheDocument()
})

it('shows an upstream failure and loads results on retry', async () => {
  upstream = 'error'
  render(page())
  const panel = await screen.findByRole('region', { name: 'Pelican test' })
  expect(await within(panel).findByText('Upstream unavailable')).toBeVisible()
  upstream = upstreamSnapshot
  await userEvent.click(within(panel).getByRole('button', { name: 'Retry' }))
  expect(
    (await within(panel).findAllByText('Matches baseline')).length
  ).toBeGreaterThan(0)
})

function renderUpstreamImage(reduceMotion = false) {
  const matchMedia = window.matchMedia.bind(window)
  vi.stubGlobal('matchMedia', (query: string) => ({
    ...matchMedia(query),
    matches: query.includes('prefers-reduced-motion') && reduceMotion,
  }))
  render(
    <QueryClientProvider client={client}>
      <PelicanUpstreamImage check={upstreamSnapshot.monitors[0].models[0]} />
    </QueryClientProvider>
  )
}

it('loads the animation on first sight and falls back once if it cannot be decoded', async () => {
  let reveal: () => void
  vi.stubGlobal(
    'IntersectionObserver',
    class {
      constructor(
        private notify: (
          entries: { target: Element; isIntersecting: boolean }[]
        ) => void
      ) {}
      observe(target: Element) {
        reveal = () => this.notify([{ target, isIntersecting: true }])
      }
      unobserve() {}
      disconnect() {}
    }
  )
  renderUpstreamImage()
  expect(api.get).not.toHaveBeenCalled()
  act(() => reveal())
  const drawing = { name: 'Drawing · up-astra' }
  const animation = await screen.findByRole('img', drawing)
  expect(api.get).toHaveBeenCalledWith(
    '/api/pelican/upstream/art/pc-astra',
    expect.objectContaining({ params: { animated: 1 }, responseType: 'blob' })
  )
  fireEvent.error(animation)
  const still = await screen.findByRole('img', drawing)
  expect(vi.mocked(api.get).mock.calls[1][1]?.params).toBeUndefined()
  fireEvent.error(still)
  expect(await screen.findByText('Failed to load image')).toBeVisible()
  expect(api.get).toHaveBeenCalledTimes(2)
})

it('uses the static screenshot directly when reduced motion is enabled', async () => {
  renderUpstreamImage(true)
  expect(
    await screen.findByRole('img', { name: 'Drawing · up-astra' })
  ).toBeVisible()
  expect(api.get).toHaveBeenCalledTimes(1)
  expect(vi.mocked(api.get).mock.calls[0][1]?.params).toBeUndefined()
})

it('displays the static screenshot when the animated request fails', async () => {
  vi.mocked(api.get).mockRejectedValueOnce(new Error('Animation unavailable'))
  renderUpstreamImage()
  expect(
    await screen.findByRole('img', { name: 'Drawing · up-astra' })
  ).toBeVisible()
  expect(
    vi.mocked(api.get).mock.calls.map(([, config]) => config?.params)
  ).toEqual([{ animated: 1 }, undefined])
})

it('keeps a place for a drawing that cannot be loaded and never asks for the drawing of a failed check', async () => {
  brokenArt.add('pc-astra')
  render(page())
  const panel = await screen.findByRole('region', { name: 'Pelican test' })
  const astra = await latestUpstreamTile(panel, 'up-astra · low')
  expect(
    await astra.findByRole('img', { name: 'Failed to load image' })
  ).toBeVisible()
  expect(
    astra.queryByRole('img', { name: 'Drawing · up-astra' })
  ).not.toBeInTheDocument()
  expect(
    (await within(panel).findAllByRole('img', { name: 'Drawing · up-mid' }))
      .length
  ).toBeGreaterThan(0)
  const requested = vi.mocked(api.get).mock.calls.map(([url]) => url)
  expect(requested).not.toContain('/api/pelican/upstream/art/pc-sol')
})

it('shows a drawing again when a newly fetched one arrives after a decode failure', async () => {
  render(page())
  const panel = await screen.findByRole('region', { name: 'Pelican test' })
  const astra = await latestUpstreamTile(panel, 'up-astra · low')
  const drawing = await astra.findByRole('img', { name: 'Drawing · up-astra' })
  fireEvent.error(drawing)
  expect(
    await astra.findByRole('img', { name: 'Failed to load image' })
  ).toBeVisible()
  await act(async () => {
    await client.invalidateQueries({ queryKey: ['pelican', 'upstream', 'art'] })
  })
  expect(
    await astra.findByRole('img', { name: 'Drawing · up-astra' })
  ).toBeVisible()
  expect(
    astra.queryByRole('img', { name: 'Failed to load image' })
  ).not.toBeInTheDocument()
})

it('releases the drawings when the page is closed', async () => {
  const { unmount } = render(page())
  const panel = await screen.findByRole('region', { name: 'Pelican test' })
  await within(panel).findAllByRole('img', { name: /^Drawing · / })
  expect(revokeObjectURL).not.toHaveBeenCalled()
  unmount()
  expect(revokeObjectURL).toHaveBeenCalledWith('blob:drawing')
})

type RecordRequestParams = UpstreamRecordsCursor & {
  monitor: number
  model?: string
}
const recordRequests = () =>
  vi
    .mocked(api.get)
    .mock.calls.filter(([url]) => url === '/api/pelican/upstream/records')
    .map(([, config]) => (config?.params ?? {}) as RecordRequestParams)

async function loadedProGroup() {
  const group = await screen.findByRole('listitem', {
    name: 'relay-pro · Pelican test',
  })
  // Wait for the second page so its records cannot race the next interaction.
  await waitFor(() =>
    expect(within(group).getAllByTitle('up-astra · low')).toHaveLength(2)
  )
  return group
}

it('reads two pages automatically and keeps the scroll position when more records are appended', async () => {
  const user = userEvent.setup()
  render(page())
  const pro = within(await loadedProGroup())
  expect(recordRequests()).toHaveLength(3)
  expect(recordRequests()).toEqual(
    expect.arrayContaining([
      { monitor: 2, model: undefined },
      {
        monitor: 2,
        model: undefined,
        before_at: 'cursor-1',
        before_id: 'pc-late',
      },
      { monitor: 7, model: undefined },
    ])
  )
  expect(pro.queryByText('No more records')).not.toBeInTheDocument()
  const recent = { name: 'relay-pro · Recent checks' }
  fireEvent.scroll(pro.getByRole('region', recent), {
    target: { scrollLeft: 250 },
  })
  await user.click(pro.getByRole('button', { name: 'Load more' }))
  await waitFor(() =>
    expect(pro.getAllByTitle('up-late · low')).toHaveLength(2)
  )
  expect(await pro.findByText('No more records')).toBeVisible()
  expect(pro.getByRole('region', recent).scrollLeft).toBe(250)
  expect(
    pro.queryByRole('button', { name: 'Load more' })
  ).not.toBeInTheDocument()
  expect(recordRequests().at(-1)).toEqual({
    monitor: 2,
    model: undefined,
    before_at: 'cursor-2',
    before_id: 'pc-mid-old',
  })
})

it('filters by model from the visible buttons, resets scrolling and keeps focus when switching back to All', async () => {
  const user = userEvent.setup()
  render(page())
  const pro = within(await loadedProGroup())
  const recent = { name: 'relay-pro · Recent checks' }
  const all = pro.getByRole('button', { name: 'All', pressed: true })
  expect(all).toBeVisible()
  expect(pro.getByRole('group', { name: 'Model' })).toHaveClass('grid-cols-1')
  for (const { model } of upstreamSnapshot.monitors[0].models) {
    expect(
      pro.getByRole('button', { name: model, pressed: false })
    ).toBeVisible()
  }
  fireEvent.scroll(pro.getByRole('region', recent), {
    target: { scrollLeft: 310 },
  })
  await user.click(pro.getByRole('button', { name: 'up-astra' }))
  await waitFor(() =>
    expect(pro.getAllByTitle('up-astra · low')).toHaveLength(1)
  )
  expect(pro.queryByTitle('up-sol · high')).not.toBeInTheDocument()
  expect(
    pro.getByRole('button', { name: 'up-astra', pressed: true })
  ).toHaveFocus()
  expect(all).toHaveAttribute('aria-pressed', 'false')
  expect(pro.getByRole('region', recent).scrollLeft).toBe(0)
  expect(recordRequests().at(-1)).toEqual({ monitor: 2, model: 'up-astra' })

  await user.click(all)
  expect(await pro.findByTitle('up-sol · high')).toBeVisible()
  expect(pro.getByRole('button', { name: 'All', pressed: true })).toHaveFocus()
  expect(
    pro.getByRole('button', { name: 'up-astra', pressed: false })
  ).toBeVisible()
})

it('selects a single long model name by keyboard without changing another group’s filter or scroll position', async () => {
  const user = userEvent.setup()
  const model = 'vendor/very-long-upstream-model-name-with-a-version-2026-12-01'
  upstream = {
    ...upstreamSnapshot,
    monitors: [
      upstreamSnapshot.monitors[0],
      {
        ...upstreamSnapshot.monitors[1],
        group: 'relay-backup',
        enabled: true,
        total: 1,
        models: [olderRecord('pc-long', model, 5)],
      },
    ],
  }
  render(page())
  const pro = within(await loadedProGroup())
  const backup = within(
    screen.getByRole('listitem', { name: 'relay-backup · Pelican test' })
  )
  const recent = { name: 'relay-pro · Recent checks' }
  fireEvent.scroll(pro.getByRole('region', recent), {
    target: { scrollLeft: 180 },
  })
  const option = backup.getByRole('button', { name: model, pressed: false })
  expect(option).toBeVisible()
  backup.getByRole('button', { name: 'All', pressed: true }).focus()
  await user.keyboard('{ArrowDown}')
  expect(option).toHaveFocus()
  await user.keyboard('{Enter}')

  const gallery = backup.getByRole('region', {
    name: 'relay-backup · Recent checks',
  })
  expect(await within(gallery).findByTitle(`${model} · low`)).toBeVisible()
  expect(
    backup.getByRole('button', { name: model, pressed: true })
  ).toHaveFocus()
  expect(recordRequests().at(-1)).toEqual({ monitor: 7, model })
  expect(pro.getByRole('button', { name: 'All', pressed: true })).toBeVisible()
  expect(pro.getAllByTitle('up-astra · low')).toHaveLength(2)
  expect(pro.getByRole('region', recent).scrollLeft).toBe(180)
})

it('keeps records in one non-shrinking row and disables paging without overflow, including an empty group', async () => {
  render(page())
  const pro = within(await loadedProGroup())
  const viewport = pro.getByRole('region', {
    name: 'relay-pro · Recent checks',
  })
  const list = within(viewport).getByRole('list')
  expect(list).toHaveClass('flex', 'flex-nowrap')
  const cards = within(list).getAllByRole('listitem')
  expect(cards).toHaveLength(6)
  for (const card of cards) expect(card).toHaveClass('shrink-0')

  const paused = within(
    screen.getByRole('listitem', { name: 'relay-paused · Pelican test' })
  )
  const empty = paused.getByRole('region', {
    name: 'relay-paused · Recent checks',
  })
  expect(await within(empty).findByText('No data available')).toBeVisible()
  expect(within(empty).queryByRole('listitem')).not.toBeInTheDocument()
  for (const group of [pro, paused]) {
    expect(group.getByRole('button', { name: 'Previous page' })).toBeDisabled()
    expect(group.getByRole('button', { name: 'Next page' })).toBeDisabled()
  }
})

it('pages by one viewport and updates only that group’s controls at each edge and after dragging the scrollbar', async () => {
  const user = userEvent.setup()
  render(page())
  const group = await loadedProGroup()
  const pro = within(group)
  const viewport = pro.getByRole('region', {
    name: 'relay-pro · Recent checks',
  })
  const previous = pro.getByRole('button', { name: 'Previous page' })
  const next = pro.getByRole('button', { name: 'Next page' })
  const paused = within(
    screen.getByRole('listitem', { name: 'relay-paused · Pelican test' })
  )

  // jsdom has no layout. Let the real ScrollArea measure two screens of records.
  const scrollBy = vi.fn()
  Object.defineProperties(viewport, {
    clientWidth: { value: 372 },
    scrollWidth: { value: 744 },
    clientHeight: { value: 240 },
    scrollHeight: { value: 240 },
    scrollBy: { value: scrollBy },
  })
  fireEvent.scroll(viewport)
  expect(previous).toBeDisabled()
  expect(next).toBeEnabled()
  await user.click(next)
  expect(scrollBy).toHaveBeenLastCalledWith(
    expect.objectContaining({ left: 372 })
  )
  fireEvent.scroll(viewport, { target: { scrollLeft: 372 } })
  expect(previous).toBeEnabled()
  expect(next).toBeDisabled()
  await user.click(previous)
  expect(scrollBy).toHaveBeenLastCalledWith(
    expect.objectContaining({ left: -372 })
  )
  fireEvent.scroll(viewport, { target: { scrollLeft: 0 } })
  expect(previous).toBeDisabled()

  const bars = group.querySelectorAll('[data-slot="scroll-area-scrollbar"]')
  expect(bars).toHaveLength(1)
  const [bar] = bars
  expect(bar).toHaveAttribute('data-orientation', 'horizontal')
  const [thumb] = bar.querySelectorAll<HTMLElement>(
    '[data-slot="scroll-area-thumb"]'
  )
  expect(thumb).toBeVisible()
  Object.defineProperty(bar, 'offsetWidth', { value: 372 })
  Object.defineProperty(thumb, 'offsetWidth', { value: 186 })
  thumb.setPointerCapture = vi.fn()
  thumb.hasPointerCapture = () => false
  fireEvent.pointerDown(thumb, { pointerId: 1, button: 0, clientX: 10 })
  fireEvent.pointerMove(thumb, { pointerId: 1, buttons: 1, clientX: 80 })
  fireEvent.pointerUp(thumb, { pointerId: 1 })
  fireEvent.scroll(viewport)
  expect(viewport.scrollLeft).toBeGreaterThan(0)
  expect(previous).toBeEnabled()
  expect(next).toBeEnabled()
  expect(paused.getByRole('button', { name: 'Previous page' })).toBeDisabled()
  expect(paused.getByRole('button', { name: 'Next page' })).toBeDisabled()
})

it('shows a failed record page apart from the rest and retries it', async () => {
  recordsError = true
  render(page())
  const pro = within(
    await screen.findByRole('listitem', { name: 'relay-pro · Pelican test' })
  )
  expect(await pro.findByText('Records unavailable')).toBeVisible()
  expect(pro.getByText(/4041 records/)).toBeVisible()
  recordsError = false
  await userEvent.click(pro.getByRole('button', { name: 'Retry' }))
  expect(await pro.findByTitle('up-sol · high')).toBeVisible()
})

it('keeps the filtered drawing and offers a retry when refreshing the last page fails', async () => {
  const user = userEvent.setup()
  render(page())
  const pro = within(await loadedProGroup())
  await user.click(pro.getByRole('button', { name: 'up-astra' }))
  await waitFor(() =>
    expect(pro.getAllByTitle('up-astra · low')).toHaveLength(1)
  )
  recordsError = true
  await act(async () => {
    await client.invalidateQueries({
      queryKey: ['pelican', 'upstream', 'records', 2, 'up-astra'],
    })
  })
  expect(await pro.findByText('Records unavailable')).toBeVisible()
  expect(pro.getByRole('img', { name: 'Drawing · up-astra' })).toBeVisible()
  expect(
    pro.queryByRole('button', { name: 'Load more' })
  ).not.toBeInTheDocument()
  recordsError = false
  await user.click(pro.getByRole('button', { name: 'Retry' }))
  await waitFor(() =>
    expect(pro.queryByText('Records unavailable')).not.toBeInTheDocument()
  )
  expect(
    pro.getByRole('button', { name: 'up-astra', pressed: true })
  ).toBeVisible()
})

it('does not keep retrying a failed second page on its own', async () => {
  const user = userEvent.setup()
  failCursorPage = true
  render(page())
  const panel = await screen.findByRole('region', { name: 'Pelican test' })
  expect(await within(panel).findByText('Records unavailable')).toBeVisible()
  // The first page is shown and only one automatic attempt was made for the
  // second one; the visitor decides whether to try again.
  expect(
    (await within(panel).findAllByTitle('up-astra · low')).length
  ).toBeGreaterThan(0)
  await waitFor(() =>
    expect(
      recordRequests().filter((params) => params?.before_at === 'cursor-1')
    ).toHaveLength(1)
  )
  expect(recordRequests()).toHaveLength(3)
  failCursorPage = false
  await user.click(within(panel).getByRole('button', { name: 'Load more' }))
  await loadedProGroup()
  expect(
    within(panel).queryByText('Records unavailable')
  ).not.toBeInTheDocument()
  expect(
    recordRequests().filter((params) => params?.before_at === 'cursor-1')
  ).toHaveLength(2)
})

it('reformats the latency and check time when the interface language changes', async () => {
  const i18n = createInstance()
  const languages = [
    'zhCN',
    'zhTW',
    'en',
    'fr',
    'ru',
    'ja',
    'vi',
    'bad_locale!',
  ]
  await i18n.init({
    lng: 'en',
    fallbackLng: false,
    resources: Object.fromEntries(
      languages.map((lang) => [lang, { translation: { Score: 'Score' } }])
    ),
  })
  render(
    <I18nextProvider i18n={i18n}>
      <QueryClientProvider client={client}>
        <PelicanPanel userId={1} isRoot={false} />
        <ModelMonitor />
      </QueryClientProvider>
    </I18nextProvider>
  )
  const card = await screen.findByRole('article')
  const relayCard = await loadedProGroup()
  for (const [index, locale] of [
    'zh-CN',
    'zh-TW',
    'en',
    'fr',
    'ru',
    'ja',
    'vi',
    undefined,
  ].entries()) {
    await act(async () => {
      await i18n.changeLanguage(languages[index])
    })
    expect(card.textContent).toContain(
      `${new Intl.NumberFormat(locale).format(1234)} ms`
    )
    expect(card.textContent).toContain(
      new Date(checked * 1000).toLocaleString(locale)
    )
    expect(relayCard.textContent).toContain(
      `${new Intl.NumberFormat(locale, { maximumFractionDigits: 2 }).format(2.345)} s`
    )
    expect(relayCard.textContent).toContain(
      new Date(upstreamChecked * 1000).toLocaleString(locale)
    )
  }
})
