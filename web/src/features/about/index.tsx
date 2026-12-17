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

function ContactInfoCard(props: { info?: LegalInfo }) {
  const { t } = useTranslation()
  const operatorName = props.info?.operator_name?.trim() ?? ''
  const contact = props.info?.contact_email?.trim() ?? ''
  const icp = props.info?.icp_license?.trim() ?? ''
  const psb = props.info?.psb_license?.trim() ?? ''

  if (!operatorName && !contact && !icp && !psb) {
    return null
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>{t('Contact')}</CardTitle>
      </CardHeader>
      <CardContent className='space-y-3 text-sm'>
        <div className='grid gap-2 sm:grid-cols-[8rem_1fr]'>
          <span className='text-muted-foreground'>{t('Operator')}</span>
          <span className={operatorName ? undefined : 'text-muted-foreground'}>
            {operatorName || t('Not configured')}
          </span>
        </div>
        {contact && (
          <div className='grid gap-2 sm:grid-cols-[8rem_1fr]'>
            <span className='text-muted-foreground'>{t('Email')}</span>
            <span>{contact}</span>
          </div>
        )}
        {icp && (
          <div className='grid gap-2 sm:grid-cols-[8rem_1fr]'>
            <span className='text-muted-foreground'>{t('ICP Filing')}</span>
            <a
              href='https://beian.miit.gov.cn/'
              target='_blank'
              rel='noopener noreferrer'
              className='text-primary hover:underline'
            >
              {icp}
            </a>
          </div>
        )}
        {psb && (
          <div className='grid gap-2 sm:grid-cols-[8rem_1fr]'>
            <span className='text-muted-foreground'>{t('PSB Filing')}</span>
            <span>{psb}</span>
          </div>
        )}
      </CardContent>
    </Card>
  )
}

// ComplianceNotice renders site-specific legal links beneath the contact card
// on every about page variant.
function ComplianceNotice(props: { info?: LegalInfo }) {
  const { t } = useTranslation()
  const showAgreement = props.info?.user_agreement_enabled ?? false
  const showPrivacy = props.info?.privacy_policy_enabled ?? false
  const showRefund = props.info?.refund_policy_enabled ?? false
  const licenseNotice = props.info?.license_notice?.trim() ?? ''

  if (!showAgreement && !showPrivacy && !showRefund && !licenseNotice) {
    return null
  }

  return (
    <div className='space-y-4 text-sm'>
      {(showAgreement || showPrivacy || showRefund) && (
        <div className='flex flex-wrap gap-x-4 gap-y-2'>
          {showAgreement && (
            <Link to='/user-agreement' className='text-primary hover:underline'>
              {t('User Agreement')}
            </Link>
          )}
          {showPrivacy && (
            <Link to='/privacy-policy' className='text-primary hover:underline'>
              {t('Privacy Policy')}
            </Link>
          )}
          {showRefund && (
            <Link to='/refund-policy' className='text-primary hover:underline'>
              {t('Refund Policy')}
            </Link>
          )}
        </div>
      )}
      {licenseNotice && (
        <p className='text-muted-foreground whitespace-pre-line text-xs leading-relaxed'>
          {licenseNotice}
        </p>
      )}
    </div>
  )
}

function AboutCompliance(props: { info?: LegalInfo }) {
  return (
    <div className='mx-auto max-w-3xl px-4 pb-12'>
      <div className='space-y-6'>
        <ContactInfoCard info={props.info} />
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
            {t('The administrator has not configured an about page yet.')}
          </p>
        </div>

        <ContactInfoCard info={props.info} />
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
