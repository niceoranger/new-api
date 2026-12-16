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
  render,
  screen,
  waitFor,
  within,
} from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'
import { ROLE } from '@/lib/roles'
import { useAuthStore } from '@/stores/auth-store'

import { PelicanPanel } from '../components/PelicanPanel'
import type { AdminState } from '../api'

const auth = useAuthStore.getState().auth
const defaults = {
  group: 'main',
  models: [] as string[],
  mode: 'chat',
  concurrency: 3,
  timeout_seconds: 180,
  interval_minutes: 180,
  enabled: false,
} as const
let client: QueryClient
let admin: AdminState

function openMonitor() {
  render(
    <QueryClientProvider client={client}>
      <PelicanPanel userId={11} isRoot />
    </QueryClientProvider>
  )
  return userEvent.setup()
}

beforeEach(() => {
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  useAuthStore.setState({
    auth: {
      ...auth,
      user: { id: 11, username: 'root', role: ROLE.SUPER_ADMIN },
    },
  })
  admin = {
    catalog: [
      { group: 'main', models: ['alpha'] },
      { group: 'backup', models: ['beta', 'gamma'] },
    ],
    schedule: { ...defaults },
    retry: [],
    prompt: 'Draw a pelican on a bicycle.',
  }
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/pelican/admin') {
      return { data: { success: true, data: admin } }
    }
    if (url === '/api/pelican') {
      return {
        data: { success: true, data: { running: !!admin.active_id, rows: [] } },
      }
    }
    if (url === '/api/channels/model-status') {
      return { data: { success: true, data: [] } }
    }
    throw new Error(url)
  })
  vi.spyOn(api, 'post').mockResolvedValue({ data: { success: true } })
  vi.spyOn(api, 'put').mockResolvedValue({ data: { success: true } })
})

afterEach(() => {
  cleanup()
  client.clear()
  vi.restoreAllMocks()
  vi.useRealTimers()
  useAuthStore.setState({ auth })
})

it('confirms the selected group and models before a manual run and leaves the schedule alone', async () => {
  admin.schedule = {
    ...defaults,
    group: 'backup',
    mode: 'responses',
    models: ['gamma'],
    enabled: true,
    timeout_seconds: 600,
  }
  const user = openMonitor()
  await user.click(await screen.findByRole('button', { name: 'Run now' }))
  const form = within(await screen.findByRole('dialog'))
  expect(form.getByLabelText('Protocol')).toHaveValue('chat')
  expect(form.getByLabelText('Timeout (seconds)')).toHaveValue(180)
  expect(form.getByLabelText('Concurrency')).toHaveValue(3)
  expect(
    form.queryByLabelText('Test interval (minutes)')
  ).not.toBeInTheDocument()
  await user.click(form.getByRole('combobox', { name: 'Select models' }))
  await user.click(await screen.findByRole('option', { name: 'alpha' }))
  await user.keyboard('{Escape}')
  await user.selectOptions(form.getByLabelText('Group'), 'backup')
  await user.click(form.getByRole('combobox', { name: 'Select models' }))
  expect(
    screen.queryByRole('option', { name: 'alpha' })
  ).not.toBeInTheDocument()
  await user.click(await screen.findByRole('option', { name: 'beta' }))
  await user.click(await screen.findByRole('option', { name: 'gamma' }))
  await user.keyboard('{Escape}')
  await user.selectOptions(form.getByLabelText('Protocol'), 'responses')
  await user.click(form.getByRole('button', { name: 'Run' }))
  const confirm = within(await screen.findByRole('alertdialog'))
  expect(confirm.getByText(/incur charges/)).toBeVisible()
  expect(confirm.getByText('beta, gamma')).toBeVisible()
  expect(api.post).not.toHaveBeenCalled()
  await user.click(confirm.getByRole('button', { name: 'Confirm' }))
  await waitFor(() =>
    expect(api.post).toHaveBeenCalledWith('/api/pelican/run', {
      group: 'backup',
      models: ['beta', 'gamma'],
      mode: 'responses',
      concurrency: 3,
      timeout_seconds: 180,
    })
  )
  expect(api.put).not.toHaveBeenCalled()
})

it('rejects empty selections, fractional concurrency and out-of-range timeout inline', async () => {
  const user = openMonitor()
  await user.click(await screen.findByRole('button', { name: 'Run now' }))
  const form = within(await screen.findByRole('dialog'))
  const concurrency = form.getByLabelText('Concurrency')
  const timeout = form.getByLabelText('Timeout (seconds)')
  await user.clear(concurrency)
  await user.type(concurrency, '1.5')
  await user.clear(timeout)
  await user.type(timeout, '601')
  await user.click(form.getByRole('button', { name: 'Run' }))
  expect(await form.findByText('Pick at least one model')).toBeVisible()
  expect(concurrency).toHaveAttribute('aria-invalid', 'true')
  expect(timeout).toHaveAccessibleDescription(
    'Enter a whole number from 10 to 600.'
  )
  expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  expect(api.post).not.toHaveBeenCalled()
})

it('requires valid intervals and confirmation to enable a default-off schedule without starting a run', async () => {
  const user = openMonitor()
  await user.click(
    await screen.findByRole('button', { name: /Schedule · Disabled/ })
  )
  const form = within(await screen.findByRole('dialog'))
  const toggle = form.getByRole('switch', { name: 'Scheduled checks' })
  const interval = form.getByLabelText('Test interval (minutes)')
  expect(toggle).not.toBeChecked()
  expect(interval).toHaveValue(180)
  await user.click(toggle)
  await user.click(form.getByRole('combobox', { name: 'Select models' }))
  await user.click(await screen.findByRole('option', { name: 'alpha' }))
  await user.keyboard('{Escape}')
  await user.clear(interval)
  await user.type(interval, '59')
  await user.click(form.getByRole('button', { name: 'Save' }))
  expect(await form.findByText(/whole number from 60/)).toBeVisible()
  await user.clear(interval)
  await user.type(interval, '60')
  await user.click(form.getByRole('button', { name: 'Save' }))
  const confirm = within(await screen.findByRole('alertdialog'))
  expect(confirm.getByText(/incur charges/)).toBeVisible()
  expect(api.put).not.toHaveBeenCalled()
  await user.click(confirm.getByRole('button', { name: 'Confirm' }))
  await waitFor(() =>
    expect(api.put).toHaveBeenCalledWith('/api/pelican/schedule', {
      ...defaults,
      models: ['alpha'],
      enabled: true,
      interval_minutes: 60,
    })
  )
  expect(api.post).not.toHaveBeenCalled()
})

it('allows disabling a schedule whose model was removed from the catalog', async () => {
  admin.schedule = { ...defaults, enabled: true, models: ['retired'] }
  const user = openMonitor()
  await user.click(
    await screen.findByRole('button', { name: /Schedule · Enabled/ })
  )
  await user.click(
    await screen.findByRole('switch', { name: 'Scheduled checks' })
  )
  await user.click(screen.getByRole('button', { name: 'Save' }))
  await waitFor(() =>
    expect(api.put).toHaveBeenCalledWith('/api/pelican/schedule', {
      ...admin.schedule,
      enabled: false,
    })
  )
  expect(screen.queryByRole('alertdialog')).not.toBeInTheDocument()
  expect(api.post).not.toHaveBeenCalled()
})

it('stops only the active task and keeps its control available after a business error', async () => {
  admin.active_id = 'running-task'
  vi.mocked(api.post).mockResolvedValueOnce({
    data: { success: false, message: 'Stop rejected' },
  })
  const user = openMonitor()
  await user.click(await screen.findByRole('button', { name: 'Stop' }))
  expect(api.post).toHaveBeenCalledWith('/api/pelican/stop', {
    task_id: 'running-task',
  })
  expect(await screen.findByText('Stop rejected')).toBeVisible()
  expect(screen.getByRole('button', { name: 'Stop' })).toBeEnabled()
  expect(
    screen.queryByRole('button', { name: 'Run now' })
  ).not.toBeInTheDocument()
})

it('prevents repeated stop requests while the server finishes the active round', async () => {
  admin.active_id = 'running-task'
  const user = openMonitor()
  await user.click(await screen.findByRole('button', { name: 'Stop' }))
  expect(
    await screen.findByRole('button', { name: 'Stopping...' })
  ).toBeDisabled()
  expect(api.post).toHaveBeenCalledTimes(1)
})

it('limits scheduled checks to 64 selected models', async () => {
  const models = Array.from({ length: 64 }, (_, i) => `model-${i}`)
  admin.catalog = [{ group: 'main', models: [...models, 'extra'] }]
  admin.schedule = { ...defaults, models }
  const user = openMonitor()
  await user.click(
    await screen.findByRole('button', { name: /Schedule · Disabled/ })
  )
  const form = within(await screen.findByRole('dialog'))
  await user.click(form.getByRole('combobox', { name: 'Select models' }))
  await user.click(await screen.findByRole('option', { name: 'extra' }))
  expect(await form.findByText('Count must be between 1 and 64')).toBeVisible()
  expect(form.getByText('Models · 64 / 64')).toBeVisible()
  expect(api.put).not.toHaveBeenCalled()
})

it.each([
  { label: 'Retry · gamma', models: ['gamma'] },
  { label: 'Retry all', models: ['beta', 'gamma'] },
])(
  'confirms $label against just the failed models in one round',
  async ({ label, models }) => {
    admin.retry = [
      {
        task_id: 'last',
        group: 'main',
        mode: 'chat',
        models: ['beta', 'gamma'],
      },
    ]
    const user = openMonitor()
    await user.click(
      await screen.findByRole('button', { name: 'Retry failed models' })
    )
    await user.click(await screen.findByRole('button', { name: label }))
    const confirm = within(await screen.findByRole('alertdialog'))
    expect(confirm.getByText(/incur charges/)).toBeVisible()
    expect(confirm.getByText('main · chat')).toBeVisible()
    expect(api.post).not.toHaveBeenCalled()
    await user.click(confirm.getByRole('button', { name: 'Confirm' }))
    await waitFor(() =>
      expect(api.post).toHaveBeenCalledWith('/api/pelican/retry', {
        task_id: 'last',
        models,
      })
    )
  }
)

it('keeps retries tied to their own group and protocol when several rounds failed', async () => {
  admin.retry = [
    {
      task_id: 'slow-round',
      group: 'main',
      mode: 'chat',
      models: ['alpha'],
    },
    {
      task_id: 'flaky-round',
      group: 'backup',
      mode: 'responses',
      models: ['gamma'],
    },
  ]
  const user = openMonitor()
  await user.click(
    await screen.findByRole('button', { name: 'Retry failed models' })
  )
  expect(
    screen.queryByRole('button', { name: 'Retry all' })
  ).not.toBeInTheDocument()
  await user.click(
    await screen.findByRole('button', {
      name: 'Retry · backup · responses · gamma',
    })
  )
  let confirm = within(await screen.findByRole('alertdialog'))
  expect(confirm.getByText('backup · responses')).toBeVisible()
  await user.click(confirm.getByRole('button', { name: 'Confirm' }))
  await waitFor(() =>
    expect(api.post).toHaveBeenCalledWith('/api/pelican/retry', {
      task_id: 'flaky-round',
      models: ['gamma'],
    })
  )
  await user.click(
    await screen.findByRole('button', { name: 'Retry failed models' })
  )
  await user.click(
    await screen.findByRole('button', { name: 'Retry all · main · chat' })
  )
  confirm = within(await screen.findByRole('alertdialog'))
  expect(confirm.getByText('main · chat')).toBeVisible()
  await user.click(confirm.getByRole('button', { name: 'Confirm' }))
  await waitFor(() =>
    expect(api.post).toHaveBeenCalledWith('/api/pelican/retry', {
      task_id: 'slow-round',
      models: ['alpha'],
    })
  )
})

it('disables an open retry confirmation as soon as polling reports a newer round', async () => {
  vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] })
  admin = {
    ...admin,
    retry: [
      { task_id: 'first', group: 'main', mode: 'chat', models: ['gamma'] },
    ],
  }
  const user = openMonitor()
  await user.click(
    await screen.findByRole('button', { name: 'Retry failed models' })
  )
  await user.click(await screen.findByRole('button', { name: 'Retry all' }))
  const confirm = within(await screen.findByRole('alertdialog'))
  admin = {
    ...admin,
    retry: [
      { task_id: 'second', group: 'main', mode: 'chat', models: ['gamma'] },
    ],
  }
  await act(() => vi.advanceTimersByTimeAsync(15000))
  expect(
    await confirm.findByText(
      'The retry list changed. Review the latest results.'
    )
  ).toBeVisible()
  expect(confirm.getByRole('button', { name: 'Confirm' })).toBeDisabled()
  expect(api.post).not.toHaveBeenCalled()
})
