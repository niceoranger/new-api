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
import { z } from 'zod'

export type Catalog = { group: string; models: string[] }[]

export const limits = {
  concurrency: { min: 1, max: 8 },
  timeout_seconds: { min: 10, max: 600 },
  interval_minutes: { min: 60, max: 10080 },
} as const

function integer(range: { min: number; max: number }) {
  return z.number().int().min(range.min).max(range.max)
}

export function pelicanConfig(catalog: Catalog, scheduled: boolean) {
  const targets = z
    .object({
      group: z.string().min(1),
      models: z.array(z.string()).max(64),
      enabled: z.boolean(),
    })
    .superRefine((config, ctx) => {
      // A removed model must not prevent turning off an existing schedule.
      if (scheduled && !config.enabled) return
      const group = catalog.find((entry) => entry.group === config.group)
      if (!group) ctx.addIssue({ code: 'custom', path: ['group'] })
      if (
        !config.models.length ||
        config.models.some((model) => !group?.models.includes(model))
      ) {
        ctx.addIssue({ code: 'custom', path: ['models'] })
      }
    })
  // Keep catalog validation independent of missing or fractional numeric fields.
  return targets.and(
    z.object({
      mode: z.enum(['chat', 'responses']),
      concurrency: integer(limits.concurrency),
      timeout_seconds: integer(limits.timeout_seconds),
      interval_minutes: integer(limits.interval_minutes),
    })
  )
}

export type Config = z.infer<ReturnType<typeof pelicanConfig>>
