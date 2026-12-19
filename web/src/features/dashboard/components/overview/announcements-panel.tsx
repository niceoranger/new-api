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
import { Bell, ChevronRight } from 'lucide-react'
import { useState } from 'react'
import { useTranslation } from 'react-i18next'

import { RichContent } from '@/components/rich-content'
import { Button } from '@/components/ui/button'
import { IconBadge } from '@/components/ui/icon-badge'
import { useAnnouncements } from '@/features/dashboard/hooks/use-status-data'
import { getPreviewText } from '@/features/dashboard/lib'
import type { AnnouncementItem } from '@/features/dashboard/types'
import { getNotice } from '@/lib/api'
import { getAnnouncementColorClass } from '@/lib/colors'
import { requireServerSuccess } from '@/lib/server-error-message'
import { formatDateTimeObject } from '@/lib/time'
import { cn } from '@/lib/utils'

import { PanelWrapper } from '../ui/panel-wrapper'
import { AnnouncementDetailModal } from './announcement-detail-dialog'

export function AnnouncementsPanel(props: { includeNotice?: boolean }) {
  const { t } = useTranslation()
  const { items: list, loading } = useAnnouncements()
  const [selectedAnnouncement, setSelectedAnnouncement] =
    useState<AnnouncementItem | null>(null)
  // Share the header's public notice query. Legacy servers may return plain text.
  const notice = useQuery({
    queryKey: ['notice'],
    queryFn: async () => requireServerSuccess(await getNotice()),
    staleTime: 5 * 60 * 1000,
    enabled: Boolean(props.includeNotice),
  })
  const payload: typeof notice.data | string = notice.data
  const text = typeof payload === 'string' ? payload : payload?.data
  const noticeText = props.includeNotice ? text?.trim() : ''

  return (
    <PanelWrapper
      title={
        <h3 className='flex items-center gap-2 text-base'>
          <IconBadge tone='primary' size='sm'>
            <Bell />
          </IconBadge>
          {t('Announcements')}
        </h3>
      }
      loading={!noticeText && !list.length && (loading || notice.isLoading)}
      empty={!noticeText && !list.length}
      emptyMessage={
        props.includeNotice && notice.isError
          ? t('Failed to load')
          : t('console.noNotices')
      }
      height={props.includeNotice ? 'h-24' : 'h-72'}
      className='rounded-xl'
      contentClassName='p-0 sm:p-0'
    >
      <div
        className={cn(
          'divide-y overflow-y-auto',
          props.includeNotice ? 'max-h-72' : 'h-72'
        )}
      >
        {noticeText && (
          <div className='px-4 py-3 text-sm leading-relaxed wrap-anywhere sm:px-5'>
            <RichContent mode='markdown' content={noticeText} />
          </div>
        )}
        {list.map((item, index) => (
          <Button
            key={item.id ?? index}
            variant='ghost'
            onClick={() => setSelectedAnnouncement(item)}
            className='h-auto w-full justify-start gap-2.5 rounded-none px-4 py-3 text-left whitespace-normal focus-visible:ring-inset sm:px-5'
          >
            <span
              className={cn(
                'size-2 shrink-0 rounded-full',
                getAnnouncementColorClass(item.type)
              )}
              aria-hidden='true'
            />
            <span className='flex min-w-0 flex-1 flex-col gap-1'>
              <span className='line-clamp-2 wrap-anywhere'>
                {getPreviewText(item.content)}
              </span>
              {item.publishDate && (
                <time className='text-muted-foreground text-xs font-normal'>
                  {formatDateTimeObject(new Date(item.publishDate))}
                </time>
              )}
            </span>
            <ChevronRight
              className='text-muted-foreground'
              aria-hidden='true'
            />
          </Button>
        ))}
      </div>
      <AnnouncementDetailModal
        open={selectedAnnouncement !== null}
        onOpenChange={(open) => {
          if (!open) setSelectedAnnouncement(null)
        }}
        announcement={selectedAnnouncement}
      />
    </PanelWrapper>
  )
}
