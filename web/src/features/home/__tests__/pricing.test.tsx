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
import type { QueryClient } from '@tanstack/react-query'
import { screen } from '@testing-library/react'
import userEvent from '@testing-library/user-event'
import { beforeEach, expect, test, vi } from 'vitest'

import { api } from '@/lib/api'

import { Pricing } from '../components'
import {
  createHomeTestClient,
  pricingData,
  renderWithRouter,
  setupHomeTestEnvironment,
} from './test-environment'

setupHomeTestEnvironment()

let client: QueryClient

beforeEach(() => {
  client = createHomeTestClient()
})

test('renders one card per published group in API order and flags the cheapest as recommended', async () => {
  await renderWithRouter(<Pricing />, { client })

  const cards = screen.getAllByTestId('home-plan-card')
  expect(cards.map((card) => card.querySelector('h3')?.textContent)).toEqual([
    'default',
    'vip',
    'svip',
  ])
  expect(cards.map((card) => card.dataset.featured)).toEqual([
    'false',
    'true',
    'false',
  ])
  expect(
    screen.getByRole('heading', { name: '3 no-downgrade plans' })
  ).toBeVisible()
  expect(screen.getAllByText('Recommended')).toHaveLength(1)
  expect(screen.getByText('0.3X')).toBeVisible()
  expect(screen.getByText('1X')).toBeVisible()
})

test('prices the official usage example at the group ratio and states the saving', async () => {
  await renderWithRouter(<Pricing />, { client })

  const cards = screen.getAllByTestId('home-plan-card')
  expect(cards[1]).toHaveTextContent('Official $100 usage')
  expect(cards[1]).toHaveTextContent('≈ $30')
  expect(
    screen.getByText('Estimated saving').nextElementSibling
  ).toHaveTextContent('70%')
  expect(screen.getByText('Acme Gateway · vip')).toBeVisible()
})

test('hides the saving comparison when no group is cheaper than list price', async () => {
  client.setQueryData(
    ['pricing'],
    pricingData({
      default: { description: '', ratio: 1 },
      premium: { description: '', ratio: 1.5 },
    })
  )

  await renderWithRouter(<Pricing />, { client })

  const cards = screen.getAllByTestId('home-plan-card')
  expect(cards).toHaveLength(2)
  // The cheapest group is still highlighted, but there is no saving to advertise
  expect(cards[0].dataset.featured).toBe('true')
  expect(screen.getByText('Recommended')).toBeVisible()
  expect(screen.queryByText('Estimated saving')).not.toBeInTheDocument()
})

test('shows the empty state instead of plan cards when no group is published', async () => {
  client.setQueryData(['pricing'], pricingData({}))

  await renderWithRouter(<Pricing />, { client })

  expect(
    screen.getByText(
      'No groups are published yet. Check the model plaza for the latest availability.'
    )
  ).toBeVisible()
  expect(screen.queryAllByTestId('home-plan-card')).toHaveLength(0)
  // Without a count the heading falls back to the generic wording
  expect(
    screen.getByRole('heading', { name: 'No-downgrade plans' })
  ).toBeVisible()
})

test('shows an error state with a working retry when pricing cannot be loaded', async () => {
  const user = userEvent.setup()
  client.removeQueries({ queryKey: ['pricing'] })
  const get = vi.spyOn(api, 'get').mockRejectedValue(new Error('network down'))

  await renderWithRouter(<Pricing />, { client })

  expect(
    await screen.findByText(
      "Couldn't load group pricing. Please try again later."
    )
  ).toBeVisible()
  expect(get).toHaveBeenCalledTimes(1)

  await user.click(screen.getByRole('button', { name: 'Retry' }))

  await screen.findByText(
    "Couldn't load group pricing. Please try again later."
  )
  expect(get).toHaveBeenCalledTimes(2)
})
