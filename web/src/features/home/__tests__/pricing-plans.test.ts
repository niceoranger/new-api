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
import { describe, expect, test } from 'vitest'

import {
  buildHomePlans,
  EXAMPLE_LIST_PRICE,
  formatGroupRatio,
  getRecommendedPlan,
} from '../lib/pricing-plans'

const usableGroup = {
  default: 'Pay as you go',
  vip: 'For teams',
  svip: '',
}
const groupRatio = { default: 1, vip: 0.3, svip: 0.6 }

describe('buildHomePlans', () => {
  test('keeps the API order, reads each ratio from group_ratio and prices $100 of list usage', () => {
    const plans = buildHomePlans(usableGroup, groupRatio)

    expect(plans.map((plan) => plan.name)).toEqual(['default', 'vip', 'svip'])
    expect(plans.map((plan) => plan.ratio)).toEqual([1, 0.3, 0.6])
    expect(plans.map((plan) => plan.exampleCost)).toEqual([
      EXAMPLE_LIST_PRICE,
      30,
      60,
    ])
    expect(plans[1].description).toBe('For teams')
  })

  test('flags only the lowest-ratio group as recommended', () => {
    const plans = buildHomePlans(usableGroup, groupRatio)

    expect(plans.map((plan) => plan.recommended)).toEqual([false, true, false])
    expect(getRecommendedPlan(plans)?.name).toBe('vip')
  })

  test('recommends nothing when every group has the same ratio', () => {
    const plans = buildHomePlans(
      { default: 'Default group', vip: 'VIP group' },
      { default: 1, vip: 1 }
    )

    expect(plans.map((plan) => plan.recommended)).toEqual([false, false])
    expect(getRecommendedPlan(plans)).toBeNull()
  })

  test('does not recommend anything when a single group is published', () => {
    const plans = buildHomePlans({ default: '' }, { default: 0.5 })

    expect(plans).toHaveLength(1)
    expect(plans[0].recommended).toBe(false)
    expect(getRecommendedPlan(plans)).toBeNull()
  })

  test('keeps a free group at ratio 0 and falls back to 1 when no ratio is configured', () => {
    const plans = buildHomePlans(
      { free: 'Free tier', unconfigured: 'Legacy' },
      { free: 0 }
    )

    expect(plans.map((plan) => plan.ratio)).toEqual([0, 1])
    expect(plans[0].exampleCost).toBe(0)
    expect(plans[0].recommended).toBe(true)
  })

  test('accepts the older { desc, ratio } shape of usable_group', () => {
    const plans = buildHomePlans(
      { vip: { desc: 'For teams', ratio: 99 } },
      { vip: 0.3 }
    )

    expect(plans[0].description).toBe('For teams')
    expect(plans[0].ratio).toBe(0.3)
  })

  test('returns no plans when nothing is published', () => {
    expect(buildHomePlans({}, groupRatio)).toEqual([])
  })
})

describe('formatGroupRatio', () => {
  test.each([
    [1, '1X'],
    [0, '0X'],
    [0.3, '0.3X'],
    [0.25, '0.25X'],
    [0.3333, '0.333X'],
    [12.5, '12.5X'],
  ])('formats %s as %s', (ratio, expected) => {
    expect(formatGroupRatio(ratio)).toBe(expected)
  })
})
