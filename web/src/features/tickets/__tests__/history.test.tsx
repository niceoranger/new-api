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
import { render, screen, within } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { Tickets } from '..'

it('opens on the newest replies and prepends older ones using the oldest visible message ID', async () => {
  const ticket = { id: 1, title: 'Question', status: 'open', user_id: 1 }
  vi.spyOn(api, 'get').mockImplementation(async (url, config) => {
    if (url.endsWith('/ticket')) {
      return { data: { success: true, data: { items: [ticket], total: 1 } } }
    }
    const older = config?.params != null
    if (older) expect(config.params).toEqual({ before_id: 3 })
    const messages = older
      ? [{ id: 1, content: 'Original' }]
      : [
          { id: 3, content: 'Recent' },
          { id: 4, content: 'Newest' },
        ]
    return {
      data: { success: true, data: { ticket, messages, has_more: !older } },
    }
  })
  render(
    <QueryClientProvider client={new QueryClient()}>
      <Tickets />
    </QueryClientProvider>
  )
  await userEvent.click(await screen.findByText('Question'))
  const dialog = within(await screen.findByRole('dialog'))
  await dialog.findByText('Newest')
  expect(dialog.queryByText('Original')).toBeNull()
  await userEvent.click(
    dialog.getByRole('button', { name: 'Load older messages' })
  )
  await dialog.findByText('Original')
  expect(
    dialog
      .getAllByText(/^(Original|Recent|Newest)$/)
      .map((item) => item.textContent)
  ).toEqual(['Original', 'Recent', 'Newest'])
  expect(
    dialog.queryByRole('button', { name: 'Load older messages' })
  ).toBeNull()
})
