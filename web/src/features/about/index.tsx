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
import { Link } from '@tanstack/react-router'
import { useTranslation } from 'react-i18next'

import { PublicLayout } from '@/components/layout'
import { RichContent } from '@/components/rich-content'
import { Card, CardContent, CardHeader, CardTitle } from '@/components/ui/card'
import { Skeleton } from '@/components/ui/skeleton'
import { isHttpUrl, isLikelyHtml } from '@/lib/content-format'
import { requireServerSuccess } from '@/lib/server-error-message'

import { getLegalInfo } from '../legal/api'
import type { LegalInfo } from '../legal/types'
import { getAboutContent } from './api'

function OperatorInfoCard(props: { info?: LegalInfo }) {
  const { t } = useTranslation()
  const operator = props.info?.operator_name?.trim() ?? ''
  const contact = props.info?.contact_email?.trim() ?? ''
  const icp = props.info?.icp_license?.trim() ?? ''
  const licenseNotice = props.info?.license_notice?.trim() ?? ''

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('Operator Information')}</CardTitle>
      </CardHeader>
      <CardContent className='space-y-3 text-sm'>
        <div className='grid gap-2 sm:grid-cols-[8rem_1fr]'>
          <span className='text-muted-foreground'>{t('Operator')}</span>
          <span>{operator || t('Not configured')}</span>
          <span className='text-muted-foreground'>{t('Contact')}</span>
          <span>{contact || t('Not configured')}</span>
          <span className='text-muted-foreground'>{t('ICP License')}</span>
          <span>{icp || t('Not configured')}</span>
        </div>
        {licenseNotice && (
          <div className='border-border/60 space-y-1 border-t pt-3'>
            <p className='font-medium'>{t('License Notice')}</p>
            <p className='text-muted-foreground whitespace-pre-wrap'>
              {licenseNotice}
            </p>
          </div>
        )}
      </CardContent>
    </Card>
  )
}

// ComplianceNotice carries the operator identity, AGPL attribution and legal
// links. It is rendered for every about page variant, including one with
// custom content.
function ComplianceNotice(props: { info?: LegalInfo }) {
  const { t } = useTranslation()
  const currentYear = new Date().getFullYear()

  return (
    <div className='space-y-4 text-sm'>
      <p>
        {t('New API Project Repository:')}{' '}
        <a
          href='https://github.com/QuantumNous/new-api'
          target='_blank'
          rel='noopener noreferrer'
          className='text-primary hover:underline'
        >
          {t('https://github.com/QuantumNous/new-api')}
        </a>
      </p>
      <p className='text-muted-foreground'>
        <a
          href='https://github.com/QuantumNous/new-api'
          target='_blank'
          rel='noopener noreferrer'
          className='text-primary hover:underline'
        >
          {t('NewAPI')}
        </a>{' '}
        © {currentYear}{' '}
        <a
          href='https://github.com/QuantumNous'
          target='_blank'
          rel='noopener noreferrer'
          className='text-primary hover:underline'
        >
          {t('QuantumNous')}
        </a>{' '}
        {t('| Based on')}{' '}
        <a
          href='https://github.com/songquanpeng/one-api'
          target='_blank'
          rel='noopener noreferrer'
          className='text-primary hover:underline'
        >
          {t('One API')}
        </a>{' '}
        © 2023{' '}
        <a
          href='https://github.com/songquanpeng'
          target='_blank'
          rel='noopener noreferrer'
          className='text-primary hover:underline'
        >
          {t('JustSong')}
        </a>
      </p>
      <p className='text-muted-foreground'>
        {t('This project must be used in compliance with the')}{' '}
        <a
          href='https://github.com/QuantumNous/new-api/blob/main/LICENSE'
          target='_blank'
          rel='noopener noreferrer'
          className='text-primary hover:underline'
        >
          {t('AGPL v3.0 License')}
        </a>
        .
      </p>
      <div className='flex flex-wrap gap-x-4 gap-y-2'>
        <Link to='/user-agreement' className='text-primary hover:underline'>
          {t('User Agreement')}
        </Link>
        <Link to='/privacy-policy' className='text-primary hover:underline'>
          {t('Privacy Policy')}
        </Link>
        {props.info?.refund_policy_enabled && (
          <Link to='/refund-policy' className='text-primary hover:underline'>
            {t('Refund Policy')}
          </Link>
        )}
      </div>
    </div>
  )
}

function AboutCompliance(props: { info?: LegalInfo }) {
  return (
    <div className='mx-auto max-w-3xl px-4 pb-12'>
      <div className='space-y-6'>
        <OperatorInfoCard info={props.info} />
        <ComplianceNotice info={props.info} />
      </div>
    </div>
  )
}

function EmptyAboutState(props: { info?: LegalInfo }) {
  const { t } = useTranslation()

  return (
    <div className='mx-auto max-w-3xl px-4 py-12'>
      <div className='space-y-6'>
        <div className='space-y-2'>
          <h1 className='text-3xl font-semibold tracking-tight'>
            {t('About This Site')}
          </h1>
          <p className='text-muted-foreground'>
            {t(
              'The administrator has not configured an about page yet. Operator information is shown below.'
            )}
          </p>
        </div>

        <OperatorInfoCard info={props.info} />
        <ComplianceNotice info={props.info} />
      </div>
    </div>
  )
}

export function About() {
  const { t } = useTranslation()
  const { data, isLoading } = useQuery({
    queryKey: ['about-content'],
    queryFn: async () => requireServerSuccess(await getAboutContent()),
  })
  const { data: legalInfo } = useQuery({
    queryKey: ['legal-info'],
    queryFn: async () => requireServerSuccess(await getLegalInfo()),
  })

  const rawContent = data?.data?.trim() ?? ''
  const hasContent = rawContent.length > 0
  const isUrl = hasContent && isHttpUrl(rawContent)
  const contentIsHtml = hasContent && isLikelyHtml(rawContent)

  if (isLoading) {
    return (
      <PublicLayout>
        <div className='mx-auto flex max-w-4xl flex-col gap-4 py-12'>
          <Skeleton className='h-8 w-[45%]' />
          <Skeleton className='h-4 w-full' />
          <Skeleton className='h-4 w-[90%]' />
          <Skeleton className='h-4 w-[80%]' />
        </div>
      </PublicLayout>
    )
  }

  if (!hasContent) {
    return (
      <PublicLayout showMainContainer={false}>
        <EmptyAboutState info={legalInfo?.data} />
      </PublicLayout>
    )
  }

  if (isUrl) {
    return (
      <PublicLayout showMainContainer={false}>
        <iframe
          src={rawContent}
          className='h-[calc(100vh-3.5rem)] w-full border-0'
          title={t('About')}
          sandbox='allow-forms allow-popups allow-popups-to-escape-sandbox allow-scripts'
        />
        <AboutCompliance info={legalInfo?.data} />
      </PublicLayout>
    )
  }

  if (contentIsHtml) {
    return (
      <PublicLayout showMainContainer={false}>
        <RichContent
          mode='html'
          htmlVariant='isolated'
          content={rawContent}
          className='prose-neutral dark:prose-invert max-w-none'
        />
        <AboutCompliance info={legalInfo?.data} />
      </PublicLayout>
    )
  }

  return (
    <PublicLayout>
      <div className='mx-auto max-w-6xl px-4 py-8'>
        <RichContent
          mode='markdown'
          content={rawContent}
          className='prose-neutral dark:prose-invert max-w-none'
        />
      </div>
      <AboutCompliance info={legalInfo?.data} />
    </PublicLayout>
  )
}
