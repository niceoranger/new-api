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
import { render, screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { useState } from 'react'
import { expect, test } from 'vitest'

import { PasswordInput } from '../password-input'

function ControlledPasswordInput() {
  const [value, setValue] = useState('')

  return (
    <PasswordInput
      aria-label='Password'
      value={value}
      onChange={(event) => setValue(event.target.value)}
    />
  )
}

test('the visibility toggle names the action it will take and unmasks the value', async () => {
  const user = userEvent.setup()
  render(<PasswordInput aria-label='Password' defaultValue='secret-value' />)
  const input = screen.getByLabelText('Password')
  expect(input).toHaveAttribute('type', 'password')

  await user.click(screen.getByRole('button', { name: 'Show password' }))

  expect(input).toHaveAttribute('type', 'text')
  expect(
    screen.getByRole('button', { name: 'Hide password' })
  ).toBeInTheDocument()
})

test('revealing keeps a value that was filled into the field without the form being told', async () => {
  const user = userEvent.setup()
  render(<ControlledPasswordInput />)
  const input = screen.getByLabelText<HTMLInputElement>('Password')
  // A password manager that writes the value without dispatching input events.
  input.value = 'browser-filled'

  await user.click(screen.getByRole('button', { name: 'Show password' }))

  expect(input).toHaveAttribute('type', 'text')
  expect(input).toHaveValue('browser-filled')
})
