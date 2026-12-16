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
import { useQuery } from '@tanstack/react-query'
import { ImageOff } from 'lucide-react'
import { useEffect, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Skeleton } from '@/components/ui/skeleton'

import { getPelicanUpstreamArt, type UpstreamCheck } from '../api'

// The drawing of one check. A check whose drawing was never generated has
// nothing to show and is not asked for.
export function PelicanUpstreamImage(props: { check: UpstreamCheck }) {
  const { t } = useTranslation()
  const check = props.check
  const id = check.generation_status === 'success' ? check.id : undefined
  const query = useQuery({
    queryKey: ['pelican', 'upstream', 'art', id],
    queryFn: async ({ signal }) =>
      id ? getPelicanUpstreamArt(id, signal) : null,
    enabled: !!id,
    // The drawing of a record never changes.
    staleTime: 60 * 60_000,
    retry: false,
    meta: { errorToast: false },
  })
  const [image, setImage] = useState<{ blob: Blob; src: string } | null>(null)
  useEffect(() => {
    if (!query.data) return
    const src = URL.createObjectURL(query.data)
    setImage({ blob: query.data, src })
    return () => URL.revokeObjectURL(src)
  }, [query.data])
  // The drawing the browser could not decode. One fetched later is given a
  // fresh chance.
  const [undecodable, setUndecodable] = useState<Blob | null>(null)
  // A drawing already on screen stays until the next one is ready, so a
  // refresh never flashes a placeholder.
  const src = image && undecodable !== image.blob ? image.src : undefined
  let content: ReactNode
  if (src) {
    content = (
      <img
        src={src}
        alt={`${t('Drawing')} · ${check.model}`}
        loading='lazy'
        decoding='async'
        draggable={false}
        onError={() => setUndecodable(image?.blob ?? null)}
        className='size-full object-cover'
      />
    )
  } else if (query.isLoading) {
    content = <Skeleton className='size-full' aria-hidden='true' />
  } else {
    // A failed check has no drawing by design; only a drawing that should
    // exist but cannot be shown is announced as a failure.
    content = (
      <span
        role={id ? 'img' : undefined}
        aria-label={id ? t('Failed to load image') : undefined}
        aria-hidden={id ? undefined : true}
        className='text-muted-foreground flex size-full flex-col items-center justify-center gap-2 text-xs'
      >
        <ImageOff className='size-6' aria-hidden='true' />
        {id && t('Failed to load image')}
      </span>
    )
  }
  return (
    <div className='bg-muted/40 relative aspect-[3/2] shrink-0 overflow-hidden border-b'>
      {content}
    </div>
  )
}
