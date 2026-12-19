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
  createMemoryHistory,
  createRootRoute,
  createRoute,
  createRouter,
  RouterProvider,
} from '@tanstack/react-router'
import { fireEvent, render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import i18next from 'i18next'
import { afterEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { BillingSettings } from '..'
import type { SystemOption } from '../../types'
import { getBillingSectionNavItems } from '../section-registry'

const key = 'ChannelModelRatio'
const path = '/system-settings/billing/channel-discounts'
const save = () => screen.getByRole('button', { name: 'Save Changes' })
let client: QueryClient

function renderDiscounts(value?: string) {
  vi.spyOn(window, 'scrollTo').mockImplementation(() => {})
  vi.spyOn(api, 'get').mockImplementation(async () => ({
    data: { success: true, data: value === undefined ? [] : [{ key, value }] },
  }))
  vi.spyOn(api, 'put').mockImplementation(async (_, request) => {
    value = (request as SystemOption).value
    return { data: { success: true } }
  })
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } })
  client.setQueryData(['pricing'], [])
  const root = createRootRoute()
  const auth = createRoute({ getParentRoute: () => root, id: '_authenticated' })
  const billing = createRoute({
    getParentRoute: () => auth,
    path: 'system-settings/billing/$section',
    component: BillingSettings,
  })
  const router = createRouter({
    routeTree: root.addChildren([auth.addChildren([billing])]),
    history: createMemoryHistory({ initialEntries: [path] }),
  })
  render(
    <QueryClientProvider client={client}>
      <RouterProvider router={router} />
    </QueryClientProvider>
  )
  return userEvent.setup()
}

afterEach(() => client.clear())

test('editing a channel discount saves the full option without changing other channels or models and refreshes pricing', async () => {
  const user = renderDiscounts(
    '{"gpt-6.3-astra":{"1":0.15,"7":0.6},"other":{"1":0.8}}'
  )
  expect(getBillingSectionNavItems(i18next.t)).toContainEqual(
    expect.objectContaining({ title: 'Channel discounts', url: path })
  )
  const input = await screen.findByDisplayValue('0.15')
  expect(
    screen.getAllByRole('textbox', { name: 'Billing model' })[0]
  ).toHaveValue('gpt-6.3-astra')
  expect(screen.getAllByRole('textbox', { name: 'Channel ID' })[0]).toHaveValue(
    '1'
  )
  expect(save()).toBeDisabled()
  await user.clear(input)
  await user.type(input, '0.025')
  await user.tab()
  expect(input).toHaveValue(0.025)
  await user.click(save())
  await waitFor(() => expect(save()).toBeDisabled())
  expect(api.put).toHaveBeenCalledExactlyOnceWith('/api/option/', {
    key,
    value: '{"gpt-6.3-astra":{"1":0.025,"7":0.6},"other":{"1":0.8}}',
  })
  expect(client.getQueryState(['pricing'])?.isInvalidated).toBe(true)
  expect(
    vi.mocked(api.get).mock.calls.every(([url]) => url === '/api/option/')
  ).toBe(true)
})

test('a missing option starts empty and adding and removing its last rule round-trips the empty map', async () => {
  const user = renderDiscounts()
  expect(await screen.findByText('No rules yet')).toBeVisible()
  await user.click(screen.getByRole('button', { name: 'Add rule' }))
  await user.keyboard('vendor/model{Tab}9{Tab}1')
  await user.click(save())
  await waitFor(() =>
    expect(api.put).toHaveBeenCalledWith('/api/option/', {
      key,
      value: '{"vendor/model":{"9":1}}',
    })
  )
  await user.click(screen.getByRole('button', { name: 'Remove' }))
  await user.click(save())
  await waitFor(() =>
    expect(api.put).toHaveBeenLastCalledWith('/api/option/', {
      key,
      value: '{}',
    })
  )
})

test('incomplete rules, noncanonical channel IDs and out-of-range multipliers cannot overwrite saved discounts', async () => {
  const user = renderDiscounts('{"model":{"1":0.15}}')
  await user.click(await screen.findByRole('button', { name: 'Add rule' }))
  await user.keyboard(' {Tab}01{Tab}0')
  await user.click(save())
  expect(await screen.findByText('Model name is required')).toBeVisible()
  expect(screen.getByText('Enter a valid channel ID.')).toBeVisible()
  expect(screen.getByText('Discount rate must be greater than 0')).toBeVisible()
  const input = screen.getAllByRole('spinbutton', { name: 'Multiplier' })[1]
  fireEvent.change(input, { target: { value: '1.01' } })
  expect(await screen.findByText('Discount rate must be ≤ 1')).toBeVisible()
  expect(input).toHaveAttribute('aria-invalid', 'true')
  expect(api.put).not.toHaveBeenCalled()
})

test('a duplicate model and channel is rejected rather than replacing the first rule', async () => {
  const user = renderDiscounts('{"model":{"1":0.15}}')
  await user.click(await screen.findByRole('button', { name: 'Add rule' }))
  await user.keyboard('model {Tab}1{Tab}0.8')
  await user.click(save())
  expect(
    await screen.findByText('This model and channel already have a discount.')
  ).toBeVisible()
  expect(api.put).not.toHaveBeenCalled()
  await user.click(screen.getByRole('button', { name: 'Reset' }))
  expect(screen.getByRole('spinbutton', { name: 'Multiplier' })).toHaveValue(
    0.15
  )
})

test('an invalid saved entry prevents editing a partial map', async () => {
  renderDiscounts('{"valid":{"1":0.15},"other":{"2":"bad"}}')
  expect(await screen.findByText('Invalid channel multipliers')).toBeVisible()
  expect(
    screen.queryByRole('button', { name: 'Save Changes' })
  ).not.toBeInTheDocument()
})

test('a rejected update keeps the draft available for retry and does not invalidate pricing', async () => {
  const user = renderDiscounts('{"m":{"1":0.15}}')
  let finish!: () => void
  const pending = new Promise<void>((resolve) => {
    finish = resolve
  })
  vi.mocked(api.put).mockImplementationOnce(async () => {
    await pending
    return { data: { success: false, message: 'Rejected' } }
  })
  const input = await screen.findByRole('spinbutton', { name: 'Multiplier' })
  fireEvent.change(input, { target: { value: '0.3' } })
  await user.click(save())
  expect(
    await screen.findByRole('button', { name: 'Saving...' })
  ).toBeDisabled()
  expect(input).toBeDisabled()
  finish()
  await waitFor(() => expect(save()).toBeEnabled())
  expect(input).toBeEnabled()
  expect(input).toHaveValue(0.3)
  expect(client.getQueryState(['pricing'])?.isInvalidated).toBe(false)
})
