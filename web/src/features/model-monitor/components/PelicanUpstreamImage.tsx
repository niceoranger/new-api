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
import { useInView } from 'motion/react'
import { useEffect, useRef, useState, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { Skeleton } from '@/components/ui/skeleton'
import { useMediaQuery } from '@/hooks/use-media-query'

import { getPelicanUpstreamArt, type UpstreamCheck } from '../api'

// The drawing of one check. A check whose drawing was never generated has
// nothing to show and is not asked for.
export function PelicanUpstreamImage(props: { check: UpstreamCheck }) {
  const { t } = useTranslation()
  const check = props.check
  const id = check.generation_status === 'success' ? check.id : undefined
  // Native image lazy loading alone cannot defer the authenticated Blob request.
  const frame = useRef<HTMLDivElement>(null)
  const inView = useInView(frame, {
    once: true,
    initial: typeof IntersectionObserver === 'undefined',
  })
  const reduceMotion = useMediaQuery('(prefers-reduced-motion: reduce)')
  const [stillId, setStillId] = useState<string>()
  const animated = !reduceMotion && id !== stillId
  const query = useQuery({
    queryKey: ['pelican', 'upstream', 'art', id, animated],
    queryFn: async ({ signal }) =>
      id ? getPelicanUpstreamArt(id, signal, animated) : null,
    enabled: !!id && inView,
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
  // A missing, oversized or undecodable animation can still have a valid poster.
  const [undecodable, setUndecodable] = useState<Blob | null>(null)
  const failed =
    query.isLoadingError || query.data === null || query.data === undecodable
  useEffect(() => {
    if (failed && animated) setStillId(id)
  }, [failed, animated, id])

  let content: ReactNode
  if (image && image.blob === query.data && !failed) {
    content = (
      <img
        src={image.src}
        alt={`${t('Drawing')} · ${check.model}`}
        loading='lazy'
        decoding='async'
        draggable={false}
        onError={() => setUndecodable(image.blob)}
        className='size-full object-cover'
      />
    )
  } else if (id && (!failed || animated)) {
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
    <div
      ref={frame}
      className='bg-muted/40 relative aspect-[3/2] shrink-0 overflow-hidden border-b'
    >
      {content}
    </div>
  )
}
