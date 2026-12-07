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
import { Eye, EyeOff } from 'lucide-react'
import { useState, type ChangeEvent, type ReactNode } from 'react'
import { useTranslation } from 'react-i18next'

import { StatusBadge } from '@/components/status-badge'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Textarea } from '@/components/ui/textarea'

interface DirectPayFieldProps {
  id: string
  label: string
  description?: ReactNode
  value: string
  onChange: (value: string) => void
  /** Multi-line material such as keys and certificates uses a textarea. */
  textarea?: boolean
  type?: string
  placeholder?: string
}

/**
 * A labeled credential or address of an official payment gateway.
 */
export function DirectPayField(props: DirectPayFieldProps) {
  const descriptionId = props.description
    ? `${props.id}-description`
    : undefined
  const controlProps = {
    id: props.id,
    'aria-describedby': descriptionId,
    autoComplete: 'off',
    spellCheck: false,
    placeholder: props.placeholder,
    value: props.value,
    onChange: (event: ChangeEvent<HTMLInputElement | HTMLTextAreaElement>) =>
      props.onChange(event.target.value),
  }

  return (
    <div className='min-w-0 space-y-2'>
      <Label htmlFor={props.id}>{props.label}</Label>
      {props.textarea ? (
        <Textarea
          rows={4}
          className='font-mono text-xs break-all'
          {...controlProps}
        />
      ) : (
        <Input type={props.type} {...controlProps} />
      )}
      {props.description ? (
        <p id={descriptionId} className='text-muted-foreground text-xs'>
          {props.description}
        </p>
      ) : null}
    </div>
  )
}

interface DirectPaySecretFieldProps {
  id: string
  label: string
  description: string
  value: string
  onChange: (value: string) => void
  /** The console never receives the stored secret, only whether one exists. */
  configured: boolean
  /** Single-line symmetric secrets (e.g. APIv3 key) render as a masked input. */
  masked?: boolean
}

/**
 * A write-only gateway secret. Leaving the field empty keeps the stored value.
 */
export function DirectPaySecretField(props: DirectPaySecretFieldProps) {
  const { t } = useTranslation()
  const [revealed, setRevealed] = useState(false)
  const descriptionId = `${props.id}-description`
  const placeholder = props.configured
    ? t('payment.direct.secretPlaceholderConfigured')
    : t('payment.direct.secretPlaceholder')

  return (
    <div className='min-w-0 space-y-2'>
      <div className='flex items-center justify-between gap-2'>
        <Label htmlFor={props.id}>{props.label}</Label>
        {props.configured ? (
          <StatusBadge
            variant='success'
            copyable={false}
            label={t('payment.direct.secretConfigured')}
          />
        ) : null}
      </div>
      {props.masked ? (
        <div className='relative'>
          <Input
            id={props.id}
            type={revealed ? 'text' : 'password'}
            aria-describedby={descriptionId}
            autoComplete='new-password'
            spellCheck={false}
            className='pr-10 font-mono text-xs'
            placeholder={placeholder}
            value={props.value}
            onChange={(event) => props.onChange(event.target.value)}
          />
          <Button
            type='button'
            variant='ghost'
            size='icon'
            aria-label={revealed ? t('Hide') : t('Show')}
            className='text-muted-foreground hover:text-foreground absolute top-1/2 right-1 h-7 w-7 -translate-y-1/2'
            onClick={() => setRevealed((prev) => !prev)}
          >
            {revealed ? (
              <EyeOff className='h-4 w-4' aria-hidden='true' />
            ) : (
              <Eye className='h-4 w-4' aria-hidden='true' />
            )}
          </Button>
        </div>
      ) : (
        <Textarea
          id={props.id}
          rows={4}
          aria-describedby={descriptionId}
          autoComplete='new-password'
          spellCheck={false}
          className='font-mono text-xs break-all'
          placeholder={placeholder}
          value={props.value}
          onChange={(event) => props.onChange(event.target.value)}
        />
      )}
      <p id={descriptionId} className='text-muted-foreground text-xs'>
        {props.description}
      </p>
    </div>
  )
}
