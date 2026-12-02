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
import { useTranslation } from 'react-i18next'

import { CopyButton } from '@/components/copy-button'

import type { TutorialFile } from '../content'

/** One-line shell command with a copy affordance */
export function CommandRow(props: { command: string }) {
  return (
    <div className='group border-border bg-muted/40 flex items-center justify-between gap-3 rounded-lg border px-4 py-3'>
      <code className='text-foreground overflow-x-auto font-mono text-[13px] whitespace-pre'>
        {props.command}
      </code>
      <CopyButton
        value={props.command}
        variant='ghost'
        size='icon'
        className='text-muted-foreground size-7 shrink-0 opacity-0 transition-opacity group-hover:opacity-100 focus-visible:opacity-100'
      />
    </div>
  )
}

/**
 * Config file / code sample card: window dots, file path and a copy button,
 * mirroring the reference help page's code cards.
 */
export function FileCard(props: { file: TutorialFile; plain?: boolean }) {
  const { t } = useTranslation()

  return (
    <div className='border-border overflow-hidden rounded-xl border'>
      <div className='border-border bg-muted/50 flex items-center justify-between gap-3 border-b px-4 py-2.5'>
        <div className='flex min-w-0 items-center gap-3'>
          {!props.plain && (
            <span aria-hidden='true' className='flex shrink-0 gap-1.5'>
              <span className='size-3 rounded-full bg-[#ff5f57]' />
              <span className='size-3 rounded-full bg-[#febc2e]' />
              <span className='size-3 rounded-full bg-[#28c840]' />
            </span>
          )}
          <span className='text-muted-foreground truncate font-mono text-xs'>
            {props.file.path}
          </span>
        </div>
        <CopyButton
          value={props.file.content}
          variant='ghost'
          size='sm'
          className='text-muted-foreground shrink-0 text-xs'
        >
          {t('Copy')}
        </CopyButton>
      </div>
      <pre className='bg-card text-foreground overflow-x-auto p-5 font-mono text-xs leading-relaxed sm:text-[13px]'>
        <code>{props.file.content}</code>
      </pre>
    </div>
  )
}
