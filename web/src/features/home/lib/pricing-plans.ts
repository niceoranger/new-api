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
import { getConfiguredGroupRatio } from '@/features/pricing/lib/model-helpers'

/**
 * `/api/pricing` sends `usable_group` as group → description text. The shared
 * pricing type still describes the older `{ desc, ratio }` object, so accept
 * both and always read the multiplier from `group_ratio`.
 */
export type UsableGroupEntry = string | { desc: string; ratio: number }

export type HomePlan = {
  /** Group key as configured in the console, e.g. "vip" */
  name: string
  description: string
  ratio: number
  /** Site quota (USD) charged for $100 of list-price usage at this ratio */
  exampleCost: number
  recommended: boolean
}

/** List price used for the "official $100 usage" example on every plan card */
export const EXAMPLE_LIST_PRICE = 100

function readGroupDescription(entry: UsableGroupEntry | undefined): string {
  if (typeof entry === 'string') return entry
  if (entry && typeof entry.desc === 'string') return entry.desc
  return ''
}

/**
 * Turn the public group map into plan cards, keeping the API order.
 * The lowest-ratio group is flagged as recommended so the section always
 * highlights the best value actually published by this deployment.
 */
export function buildHomePlans(
  usableGroup: Record<string, UsableGroupEntry>,
  groupRatio: Record<string, number>
): HomePlan[] {
  const entries = Object.entries(usableGroup).map(([name, entry]) => ({
    name,
    description: readGroupDescription(entry),
    ratio: getConfiguredGroupRatio(groupRatio, name),
  }))
  if (entries.length === 0) return []

  const ratios = entries.map((entry) => entry.ratio)
  const lowestRatio = Math.min(...ratios)
  // Nothing stands out when every group costs the same
  const hasCheaperGroup = lowestRatio < Math.max(...ratios)
  const recommendedIndex = hasCheaperGroup
    ? entries.findIndex((entry) => entry.ratio === lowestRatio)
    : -1

  return entries.map((entry, index) => ({
    name: entry.name,
    description: entry.description,
    ratio: entry.ratio,
    exampleCost: EXAMPLE_LIST_PRICE * entry.ratio,
    recommended: index === recommendedIndex,
  }))
}

/** Ratio of the recommended plan, or null when no plan stands out */
export function getRecommendedPlan(plans: HomePlan[]): HomePlan | null {
  return plans.find((plan) => plan.recommended) ?? null
}

/** Format a group ratio as a multiplier, e.g. 0.3 → "0.3X" (matches the pricing sidebar) */
export function formatGroupRatio(ratio: number): string {
  const formatted = Number.isInteger(ratio)
    ? ratio.toString()
    : ratio.toFixed(3).replace(/0+$/, '').replace(/\.$/, '')
  return `${formatted}X`
}
