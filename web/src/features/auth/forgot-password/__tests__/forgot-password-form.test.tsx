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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { toast } from 'sonner'
import { afterEach, expect, it, vi } from 'vitest'

import { api } from '@/lib/api'

import { ForgotPasswordForm } from '../components/forgot-password-form'

const NOT_REGISTERED = 'Account is not registered'

// The status request decides whether Turnstile is required; every other GET is
// the reset request itself.
function stubRequests(resetResponse: Record<string, unknown>) {
  vi.spyOn(api, 'get').mockImplementation(async (url) => {
    if (url === '/api/status') return { data: { success: true, data: {} } }
    return { data: resetResponse }
  })
}

async function submitAddress(address: string) {
  const user = userEvent.setup()
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  })
  render(
    <QueryClientProvider client={client}>
      <ForgotPasswordForm />
    </QueryClientProvider>
  )
  await user.type(screen.getByLabelText('Email'), address)
  await user.click(screen.getByRole('button', { name: 'Send reset email' }))
}

afterEach(() => {
  vi.restoreAllMocks()
})

it('shows the server message and keeps the typed address when no account uses the address', async () => {
  stubRequests({
    success: false,
    message_key: NOT_REGISTERED,
    message: NOT_REGISTERED,
  })
  const error = vi.spyOn(toast, 'error')
  const success = vi.spyOn(toast, 'success')

  await submitAddress('nobody@example.com')

  await waitFor(() => expect(error).toHaveBeenCalledWith(NOT_REGISTERED))
  expect(success).not.toHaveBeenCalled()
  expect(screen.getByLabelText('Email')).toHaveValue('nobody@example.com')
})

it('reports the email as sent when the reset request succeeds', async () => {
  stubRequests({ success: true, message: '' })
  const success = vi.spyOn(toast, 'success')

  await submitAddress('member@example.com')

  await waitFor(() =>
    expect(success).toHaveBeenCalledWith(
      'Reset email sent, please check your inbox'
    )
  )
})
