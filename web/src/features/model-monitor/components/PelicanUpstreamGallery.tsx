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
import { useInfiniteQuery } from '@tanstack/react-query'
import { useEffect, useRef, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { ErrorState } from '@/components/error-state'
import { Button } from '@/components/ui/button'
import { Skeleton } from '@/components/ui/skeleton'
import { getServerErrorMessage } from '@/lib/server-error-message'

import { getPelicanUpstreamRecords, type UpstreamRecordsCursor } from '../api'
import { PelicanUpstreamTile } from './PelicanUpstreamTile'

const TILE_GRID =
  'grid grid-cols-[repeat(auto-fill,minmax(min(100%,13rem),1fr))] gap-3'

// The record gallery of one group, newest first. The source hands out six
// records at a time, so two pages are read before the visitor is asked.
export function PelicanUpstreamGallery(props: {
  monitor: number
  model: string
}) {
  const { t } = useTranslation()
  const query = useInfiniteQuery({
    queryKey: ['pelican', 'upstream', 'records', props.monitor, props.model],
    queryFn: ({ signal, pageParam }) =>
      getPelicanUpstreamRecords(
        {
          monitor: props.monitor,
          model: props.model || undefined,
          ...pageParam,
        },
        signal
      ),
    initialPageParam: {} as UpstreamRecordsCursor,
    getNextPageParam: (last) =>
      last.has_more && last.next_at && last.next_id
        ? { before_at: last.next_at, before_id: last.next_id }
        : undefined,
    staleTime: 60_000,
    retry: false,
    meta: { errorToast: false },
  })
  const pages = query.data?.pages.length ?? 0
  // The second page is read once on its own. When that read fails the visitor
  // decides whether to try again, so a failing source is never hammered.
  const autoRead = useRef(false)
  const { hasNextPage, isFetchingNextPage, fetchNextPage } = query
  useEffect(() => {
    if (pages !== 1 || !hasNextPage || autoRead.current) return
    autoRead.current = true
    void fetchNextPage()
  }, [pages, hasNextPage, fetchNextPage])
  const items = query.data?.pages.flatMap((page) => page.items) ?? []
  let footer: ReactNode
  if (hasNextPage) {
    footer = (
      <div className='flex justify-center'>
        <Button
          variant='outline'
          size='sm'
          disabled={isFetchingNextPage}
          onClick={() => void fetchNextPage()}
        >
          {isFetchingNextPage ? t('Loading...') : t('Load more')}
        </Button>
      </div>
    )
  } else if (pages > 1) {
    footer = (
      <p className='text-muted-foreground py-1 text-center text-xs'>
        {t('No more records')}
      </p>
    )
  }
  return (
    <div className='flex min-w-0 flex-col gap-3'>
      {query.isPending && (
        <div className={TILE_GRID} aria-hidden='true'>
          {Array.from({ length: 6 }, (_, index) => (
            <Skeleton key={index} className='aspect-[3/2] rounded-lg' />
          ))}
        </div>
      )}
      {(query.isError || query.isFetchNextPageError) && (
        <ErrorState
          className='min-h-24'
          description={getServerErrorMessage(query.error)}
          onRetry={() => void query.refetch()}
        />
      )}
      {items.length > 0 && (
        <ul className={TILE_GRID}>
          {items.map((check) => (
            <PelicanUpstreamTile
              key={check.id ?? `${check.model}/${check.completed_at}`}
              check={check}
            />
          ))}
        </ul>
      )}
      {query.isSuccess && items.length === 0 && (
        <p className='text-muted-foreground py-6 text-center text-sm'>
          {t('No data available')}
        </p>
      )}
      {footer}
    </div>
  )
}
