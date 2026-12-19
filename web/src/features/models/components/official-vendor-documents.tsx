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

import { NavLinkItem } from '@/components/layout/components/nav-link-item'
import { Alert, AlertDescription, AlertTitle } from '@/components/ui/alert'

import type { OfficialVendorDocument } from '../types'

export function OfficialVendorDocuments(props: {
  documents: OfficialVendorDocument[]
}) {
  const { t } = useTranslation()
  const failures = props.documents.filter((doc) => doc.error)
  return (
    <div className='flex min-w-0 flex-col gap-2'>
      <div className='flex flex-wrap items-baseline gap-x-3 gap-y-1 text-sm'>
        <span>{t('Official vendor documentation')}:</span>
        {props.documents.map((doc) => (
          <NavLinkItem
            key={doc.url}
            link={{ title: doc.name, href: doc.url, external: true }}
            className='break-all underline underline-offset-4'
          />
        ))}
      </div>
      {failures.length > 0 && (
        <Alert variant='destructive'>
          <AlertTitle>
            {t('Some vendor documents could not be loaded.')}
          </AlertTitle>
          <AlertDescription className='min-w-0 break-words'>
            <ul>
              {failures.map((doc) => (
                <li key={doc.url}>
                  {doc.name}: {doc.error}
                </li>
              ))}
            </ul>
          </AlertDescription>
        </Alert>
      )}
    </div>
  )
}
