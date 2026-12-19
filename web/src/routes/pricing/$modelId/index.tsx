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
import { createFileRoute, redirect } from '@tanstack/react-router'
import z from 'zod'

import { AuthenticatedLayout, PublicLayout } from '@/components/layout'
import { ModelDetails } from '@/features/pricing/components/model-details'
import { MODEL_TYPES } from '@/features/pricing/constants'
import { resolveAuthentication } from '@/lib/auth-session'
import { getModuleAccessForGuard } from '@/lib/nav-modules'
import { useAuthStore } from '@/stores/auth-store'

const modelDetailsSearchSchema = z.object({
  search: z.string().optional(),
  sort: z.string().optional(),
  vendor: z.string().optional(),
  group: z.string().optional(),
  modelType: z.enum(MODEL_TYPES).optional().catch(undefined),
  tag: z.string().optional(),
  tokenUnit: z.enum(['M', 'K']).optional(),
  view: z.enum(['card', 'table']).optional().catch(undefined),
  rechargePrice: z.boolean().optional(),
})

export const Route = createFileRoute('/pricing/$modelId/')({
  validateSearch: modelDetailsSearchSchema,
  beforeLoad: async ({ context, location }) => {
    const access = await getModuleAccessForGuard(context.queryClient, 'pricing')
    if (!access.enabled) {
      throw redirect({ to: '/' })
    }
    if (access.requireAuth) {
      await resolveAuthentication()
      const { auth } = useAuthStore.getState()
      if (!auth.user || !auth.accessToken) {
        throw redirect({
          to: '/sign-in',
          search: { redirect: location.href },
        })
      }
    }
  },
  component: ModelDetailsPage,
})

function ModelDetailsPage() {
  const signedIn = useAuthStore((s) =>
    Boolean(s.auth.user && s.auth.accessToken)
  )
  if (signedIn) {
    return (
      <AuthenticatedLayout>
        <ModelDetails />
      </AuthenticatedLayout>
    )
  }
  return (
    <PublicLayout>
      <ModelDetails />
    </PublicLayout>
  )
}
