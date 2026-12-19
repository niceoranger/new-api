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
import { expect, it } from 'vitest'

import { ProfileHeader } from '../components/profile-header'
import type { UserProfile } from '../types'

const profile: UserProfile = {
  id: 7,
  username: 'alice',
  display_name: 'Alice',
  role: 1,
  group: 'svip',
  quota: 1000000,
  used_quota: 0,
  request_count: 0,
  status: 1,
  aff_count: 0,
  aff_quota: 0,
  aff_history_quota: 0,
  created_time: 0,
}

it('shows the role, ID and email without the assigned account group', () => {
  render(
    <ProfileHeader
      profile={{ ...profile, email: 'alice@example.com' }}
      loading={false}
    />
  )

  expect(screen.getByText('User')).toBeVisible()
  expect(screen.getByText('User ID 7')).toBeVisible()
  expect(screen.getByText('@alice')).toBeVisible()
  expect(screen.getByText('alice@example.com')).toBeVisible()
  expect(screen.getAllByText('•')).toHaveLength(1)
  expect(screen.queryByText(/svip/i)).not.toBeInTheDocument()
})

it('leaves no separator after the username when there is no email', () => {
  render(<ProfileHeader profile={profile} loading={false} />)

  expect(screen.getByText('@alice')).toBeVisible()
  expect(screen.queryByText('•')).not.toBeInTheDocument()
  expect(screen.queryByText(/svip/i)).not.toBeInTheDocument()
})
