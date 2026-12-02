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
import { render, screen, waitFor } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { afterEach, beforeEach, expect, test } from 'vitest'

import { IntegrationCode } from '../components/integration-code'
import { setupHomeTestEnvironment } from './test-environment'

setupHomeTestEnvironment()

beforeEach(() => {
  window.location.hash = ''
})

afterEach(() => {
  window.location.hash = ''
})

test('stays collapsed until the summary is opened, then shows the Python snippet for this origin', async () => {
  const user = userEvent.setup()
  render(<IntegrationCode />)

  const summary = screen.getByRole('button', { name: /Quick start examples/ })
  expect(summary).toHaveAttribute('aria-expanded', 'false')
  expect(screen.queryByRole('tabpanel')).not.toBeInTheDocument()

  await user.click(summary)

  expect(summary).toHaveAttribute('aria-expanded', 'true')
  expect(screen.getByRole('tabpanel')).toHaveTextContent(
    'base_url="http://localhost:3000/v1"'
  )
})

test('expands by itself when the page targets #integration, including a later hash change', async () => {
  window.location.hash = '#integration'
  render(<IntegrationCode />)

  const summary = screen.getByRole('button', { name: /Quick start examples/ })
  await waitFor(() => expect(summary).toHaveAttribute('aria-expanded', 'true'))

  // Collapse it again, then deep-link from another section: it must reopen
  const user = userEvent.setup()
  await user.click(summary)
  expect(summary).toHaveAttribute('aria-expanded', 'false')

  window.location.hash = '#top'
  window.location.hash = '#integration'
  window.dispatchEvent(new HashChangeEvent('hashchange'))

  await waitFor(() => expect(summary).toHaveAttribute('aria-expanded', 'true'))
})

test('switching the language tab swaps the snippet and the copy button copies what is shown', async () => {
  const user = userEvent.setup()
  render(<IntegrationCode />)
  await user.click(screen.getByRole('button', { name: /Quick start examples/ }))

  await user.click(screen.getByRole('button', { name: 'Copy to clipboard' }))
  expect(await navigator.clipboard.readText()).toContain(
    'from openai import OpenAI'
  )

  await user.click(screen.getByRole('tab', { name: 'cURL' }))
  expect(screen.getByRole('tabpanel')).toHaveTextContent(
    'curl http://localhost:3000/v1/chat/completions'
  )
  expect(
    screen.queryByText(/from openai import OpenAI/)
  ).not.toBeInTheDocument()

  await user.click(screen.getByRole('button', { name: 'Copy to clipboard' }))
  expect(await navigator.clipboard.readText()).toContain(
    'curl http://localhost:3000'
  )
})
